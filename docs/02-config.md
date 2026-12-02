# 配置与覆写

## 存储布局

```
%APPDATA%\myclash\
  settings.yaml           设置
  profiles.yaml           Profile 元数据（不含正文）
  profiles\<uid>.yaml     订阅/本地配置正文
  overrides\<uid>.yaml    合并覆写
  overrides\global.js     全局脚本（跨订阅保留）
  overrides\<uid>.js      Profile 专属脚本
  core\                   mihomo HomeDir（ruleset、geo、cache.db）
  logs\core.log           内核与应用共用日志
  instance.json           运行实例信息（PID、控制 socket、内核端点）
```

## 配置管线

```
profiles/<uid>.yaml         订阅原文
      ↓ 深合并
overrides/<uid>.yaml        合并覆写（列表前插/后插/删除）
      ↓ goja 沙箱，2s 超时
overrides/global.js         全局脚本（先执行）
overrides/<uid>.js          Profile 脚本（后执行）
      ↓ 注入
Runtime YAML                端口、controller、secret、mode、log-level、TUN、DNS
      ↓
executor.ParseWithBytes      启动前校验
```

## 脚本持久化

**全局脚本放在 `overrides/global.js`，不跟随订阅 UID。**

这条规则来自一个真实故障：脚本原先按 Profile UID 存放，换订阅后 UID 变了，脚本就“消失”了。现在：

- `SaveScriptGlobal` 写全局文件，换订阅、重启都不丢。
- 旧版按 UID 存放的脚本在首次加载时自动迁移为全局脚本（`internal/config/migrate.go`）。
- `ScriptFor(uid)` 返回 `[global, uid]`，按顺序应用。
- 复制 Profile 时一并复制其专属脚本。

## Runtime 注入

`internal/config/runtime.go` 的 `normalized()` 保证每个字段都显式写出：

- 端口越界回落默认值。
- `mode`、`log-level` 归一化。
- TUN 块写全部字段（`mtu`、`gso`、`dns-mode`、`dns-hijack`、`auto-route`、`strict-route`…），
  避免 mihomo 默认值悄悄改变行为。

TUN 只在 `a.tunActive()`（勾选 TUN **且** 进程已提权）时写入 `enable: true`。

注意 `controller` 与 `secret` **不写进 Runtime YAML**。它们由 `internal/core/embedded.go`
在调用 `hub.Parse` 时通过 `hub.WithExternalController(...)` 和 `hub.WithSecret(...)`
传入，端口与 secret 在 `NewEmbedded` 里生成。写进 YAML 会让它们和内存里的 endpoint 出现
两份来源，重启后对不上。

## 规则集本地缓存

两点处理，避免启动时联网拉取规则：

1. `seedRuleProviderCache`：把 `core/ruleset` 下已有的 `.mrs` 按 mihomo 的 `md5(url)` 命名规则复制成缓存文件。
2. `pinLocalRuleProviders`：把 `type: http` 且本地已有缓存的 provider 改写成 `type: file`。

失败不阻塞启动，只记日志。

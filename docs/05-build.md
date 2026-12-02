# 构建与发布

## 环境

- Go 1.27
- MyGo 工具链：`go tool mygo`（版本跟随 `go.mod` 的 `github.com/egoist/mygo`）
- Windows 额外的资源工具：`go install github.com/tc-hib/go-winres@latest`

## 日常构建

```bash
go tool mygo dev      # 开发运行
go tool mygo build    # 构建到 build/
go test ./internal/...
```

## 版本号

版本在 `mygo.json` 的 `version` 字段。发版必须同步：

1. 改 `mygo.json` 的 `version`。
2. 重新生成资源文件（见下，`--product-version` / `--file-version`）。
3. `git tag v<version>`，与 `mygo.json` 一致。

当前：`0.12.8`。

## Windows 资源与清单（重要）

TUN 需要管理员权限，而界面与内核同进程，所以清单必须声明
`requireAdministrator`。用 `go-winres` 生成：

```bash
go-winres simply \
  --admin --manifest gui --arch amd64 --out rsrc \
  --icon resources/icon.png \
  --product-name myclash \
  --file-description "myclash 原生代理客户端" \
  --product-version 0.12.8 \
  --file-version 0.12.8

mv rsrc_windows_amd64.syso myclash_windows_amd64.syso
```

要点：

- 产物必须命名为 `myclash_windows_amd64.syso` 放在**项目根目录**。
- MyGo 构建时会检测项目自带的 `.syso`；只要文件名不是 `mygo_windows_*`，就直接采用。
- 校验是否生效：`grep -c requireAdministrator myclash_windows_amd64.syso` 应为 1。
- 副作用：在**非提权**的终端里无法用 `./myclash.exe` 直接启动
  （`Permission denied`），必须由 Explorer / 开始菜单 / `runas` 拉起。
  这是清单机制的正常行为。

> 不要为了“方便调试”去掉 `--admin`：没有它 TUN 会静默失败，
> 表现为“勾了 TUN 但走的是系统代理”。

## 随包资源

`resources/` 目录里的文件会自动随安装包分发：

- `icon.png`
- `geoip.metadb`
- `GeoSite.dat`
- `wintun.dll`（可选，见说明）

`wintun.dll` 实际上**不需要**：sing-tun 已用 `go:embed` 把 dll 编进二进制，
运行时从内存加载。放在 `resources/` 里是冗余的，可以删除。

## 安装包

MyGo 生成 NSIS 安装包，`packaging/myclash.nsh` 在安装前清理旧进程：

```nsis
nsExec::ExecToStack 'taskkill /F /IM myclash.exe'
```

升级时旧版本可能正持有 exe，这一步是必要的。

## 诊断

出问题时收集：

```
%APPDATA%\myclash\logs\core.log       内核 + 应用共用日志
%APPDATA%\myclash\logs\panic.log      崩溃堆栈
%APPDATA%\myclash\logs\startup.log    启动阶段轨迹
%APPDATA%\myclash\instance.json       实例与内核端点
```

# 构建与发布

## 环境

- Go 1.27
- MyGo 工具链：`go tool mygo`（版本跟随 `go.mod` 的 `github.com/egoist/mygo`）
- Windows 资源对象由 `go run ./internal/winres` 生成，不需要额外工具

## 日常构建

```bash
go tool mygo dev      # 开发运行
go tool mygo build    # 构建到 build/
go test ./internal/...
```

## 版本号

版本在 `mygo.json` 的 `version` 字段，资源文件也从它取值。发版流程：

1. 改 `mygo.json` 的 `version`。
2. `go run ./internal/winres -arch amd64,arm64`（重新生成资源对象）。
3. `git tag v<version>`，与 `mygo.json` 一致。

当前：`0.15.7`。

## Windows 资源与清单（重要）

TUN 需要管理员权限，而界面与内核同进程，所以清单必须声明
`requireAdministrator`。资源对象由仓库内的生成器产生：

```bash
go run ./internal/winres -arch amd64,arm64
```

它会读取 `mygo.json`（名称、版本）和 `resources/icon.png`，生成

- `myclash_windows_amd64.syso`
- `myclash_windows_arm64.syso`

要点：

- **每个目标架构一份**。`.syso` 是 COFF 对象，Go 只链接与目标架构匹配的那份；
  只提交 amd64 一份时，arm64 产物会**没有清单**（无 UAC、TUN 永远不可用）。
  这正是 0.12.8 之前 arm64 安装包的真实状态。
- 生成文件不入库（见 `.gitignore`），构建前生成即可；CI 会校验成品
  exe 里含 `requireAdministrator`。
- 校验是否生效：
  `grep -a -c requireAdministrator build/windows-arm64/myclash.exe` 应为 1。
- 副作用：在**非提权**的终端里无法用 `./myclash.exe` 直接启动
  （`Permission denied`），必须由 Explorer / 开始菜单 / `runas` 拉起。
  这是清单机制的正常行为。

> 不要为了“方便调试”去掉 `requireAdministrator`：没有它 TUN 会静默失败，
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

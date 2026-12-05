# 架构

## 进程模型

**一个二进制，一个进程。** 界面、mihomo 内核、托盘、系统代理、TUN 全都在同一个进程里。

这不是省略，而是刻意的取舍：

- 拆成 GUI + 内核子进程需要 IPC、生命周期协商、两套运行时，内存翻倍而收益很小。
- 代价是 TUN 需要**整个进程**具备管理员权限，因此用程序清单（manifest）声明提权，见 [03-tun.md](03-tun.md)。

## 包结构

```
main.go                  入口；panic 写入 logs/panic.log
internal/app/            组合根、页面（page_*.go）、托盘、生命周期
  app.go                 App 结构、Run、ready、启动编排
  core_runtime.go        内核启停状态机（异步、代际保护）
  instance.go            单实例控制 socket + instance.json
  tray.go                托盘菜单、退出入口
  exit_supervisor.go     退出看门狗（先布防，再走 graceful 路径）
  page_*.go              各页面
  tun_probe.go           TUN 网卡探测（按名字派生的 GUID）
  tun_cleanup.go         网卡清理（只清理本应用写入的名字）
  failover.go            节点失效时的自动切换
  ruleset_*.go           规则集本地缓存与本地化
internal/core/           Host 接口、Embedded（同进程 mihomo）、REST 客户端、日志捕获
internal/config/         Profile 库、订阅、覆写链、Runtime 生成
internal/platform/       系统代理、TUN 设备、进程、提权、路径
internal/settings/       设置 schema 与默认值
internal/ui/             外壳、主题、widgets
internal/ui/acrylic/     亚克力控件
```

依赖方向：`main → app → {ui, core, config, settings, platform}`。
`platform` 只依赖标准库与 `golang.org/x/sys`。

## 内核宿主

`internal/core` 定义 `Host` 接口：

```go
type Host interface {
    Start(ctx context.Context, cfg []byte) error
    Reload(ctx context.Context, cfg []byte) error
    SetMode(ctx context.Context, mode string) error
    Stop(ctx context.Context) error
    Endpoint() Endpoint
    Kind() Kind
}
```

目前只有一个实现：`Embedded`，同进程调用 `hub.Parse`。

- REST 只绑 `127.0.0.1`，secret 每次启动随机生成。
- HomeDir 固定为 `%APPDATA%\myclash\core`，缓存与规则集不散落在用户目录。
- 停止走 `executor.Shutdown()`，再带超时等待端口释放。

## 启动编排（`Run` → `ready`）

1. `mygo.App.SetName("myclash")` 固定数据目录名。
2. 探测已运行实例（`instance.json` + 控制 socket），有则把窗口拉起来并退出。
3. 取 MyGo 单实例锁，最多等 8 秒；超时询问用户是否结束旧进程。
4. `ready()`：写 `instance.pid`、启动控制 socket、加载设置/配置、装 Geo 数据、接管崩溃遗留的系统代理快照。
5. 启动内核（异步 worker，UI 线程不碰磁盘）。
6. 内核就绪 → 启动流量/连接/日志流 → 恢复代理选择 → 按需验证 TUN。

## 内核启停状态机

`internal/app/core_runtime.go`：

- 状态：`coreStopped / coreStarting / coreRunning / coreStopping`。
- 每次启动递增 `coreGen`；异步结果回来时若代际已变，直接丢弃并停掉新宿主，避免两次启动互相覆盖。
- 停止不阻塞 UI：在 worker 上 `host.Stop(ctx)`，带超时。
- 任何 `Start`/`Stop` 期间重复点击都被合并，不会叠加。

## 错误可见性

界面上的错误同时写入 `%APPDATA%\myclash\logs\core.log`：

- mihomo 自己的日志通过 logrus hook 捕获（`internal/core/capture.go`）。
- 应用侧用 `writeLogFile` 写同一文件，同一时间线。
- panic 写 `logs/panic.log`，启动阶段写 `logs/startup.log`。

目的很直接：出问题时用户不需要截图，直接发日志文件。

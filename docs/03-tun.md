# TUN

## 一个关键事实：wintun.dll 不在磁盘上

mihomo 通过 sing-tun 使用 Wintun。sing-tun 把 dll **编译进二进制**：

```go
//go:embed amd64/wintun.dll
var dllContent []byte
```

运行时从内存加载：

```go
module, err := memmod.LoadLibrary(dllContent)
```

所以在整台电脑上搜索 `wintun.dll`，只会在 Go 模块缓存里找到它，**安装目录里没有**。
这是正常的，不是文件缺失。之前“TUN 创建失败”与 dll 无关。

## 管理员权限怎么来

TUN 需要创建虚拟网卡并改路由，必须管理员权限。由于界面和内核在同一进程，规则很简单：

**程序清单声明 `requireAdministrator`，启动时由 Windows 提权。**

- 清单由仓库内的 `go run ./internal/winres` 生成，**每个架构一份**
  （`myclash_windows_amd64.syso`、`myclash_windows_arm64.syso`）。`.syso` 是
  架构相关的 COFF 对象，只提交 amd64 一份时 arm64 产物没有任何清单：没有 UAC，
  `IsElevated()` 恒为 false，TUN 永远不可用。
- UAC 调到最低（从不通知）时静默通过，不弹窗。
- 因此**每次运行都带管理员权限**。界面里保留的「以管理员身份重启」只用于从普通
  权限的终端手工启动开发构建的情况，正常发行版不会走到。
- 生成命令见 [05-build.md](05-build.md)。

> 曾经尝试过运行期自我提权（ShellExecute `runas` + 等待旧 PID 退出）。在这台机器上
> 返回 `Access is denied`，并且会出现旧进程未退出、新进程已启动的双实例状态。
> 已彻底移除，改为清单声明。

## 网卡生命周期

| 阶段 | 行为 | 位置 |
|---|---|---|
| 启动前 | 删除**属于 myclash** 的残留 Wintun 设备（上次崩溃遗留） | `RemoveStaleTunAdapters` |
| 启动内核 | mihomo 创建虚拟网卡，地址 `198.18.0.1/30` | mihomo |
| 运行中 | 只读探测，不做修改 | `probeTUNAdapter` |
| 关闭 TUN | 删除 myclash 的 Wintun 设备 | `cleanupTunAdapter("关闭 TUN")` |
| 退出应用 | 内核停止后删除设备 | `finishShutdown` |
| 强制退出 | 看门狗终止进程前删除设备 | `beginSupervisedQuit` |
| 异常崩溃 | 下次启动时由“启动前”那一步清理 | `RemoveStaleTunAdapters` |

### 只删自己的设备

Wintun 设备是**全机器共享**的，其它 Clash/VPN 客户端也用 `ROOT\WINTUN\xxxx`。
因此清理逻辑按设备名匹配 `myclash`（以及 `myclash #N`），
**绝不删除其它程序的设备**。

早期版本用 `Get-NetAdapter | Where InterfaceDescription -match 'Wintun'` 全删，
既会误删别人的网卡，也会删掉自己刚创建的那一个 —— 这正是“日志说 TUN 起来了，
系统里却看不到网卡”的根因。现已修正，并有单元测试
（`internal/platform/tun_windows_test.go`）。

### 设备删除的实现

`Remove-NetAdapter` 在部分 Windows 安装上不存在（本机就缺失，
`NetAdapter` 模块不完整）。改用系统自带的 `pnputil`：

```
pnputil /remove-device ROOT\WINTUN\0000
```

枚举设备用 `Get-PnpDevice -Class Net`，稳定且无需额外模块。

## 探测网卡：GUID 优先，名字兜底

网卡的身份**不是**显示名，而是 GUID。sing-tun 在创建时这样算：

```go
hash := md5("wintun" + name)      // tun_windows.go
wintun.CreateAdapter(name, "Wintun", &hash)
```

同一个名字永远得到同一个 GUID，Wintun 也据此复用设备。所以：

| 顺序 | 依据 | 作用 |
|---|---|---|
| 1 | **名字**（配置里的 `device`） | 本应用唯一会写入配置的名字，也是唯一会删除的名字 |
| 2 | GUID `md5("wintun"+名字)` | 用于在运行时找到该名字对应的设备；**它不是身份**：所有 sing-tun 客户端对同一名字算出同一个 GUID |
| 3 | `Meta` | mihomo 的回退名。可以观察、可以显示，**永不删除**：它属于每一个 sing-tun 客户端 |

实现：`tunAdapterGUID`（`internal/app/tun_probe.go`）复现同一算法，
`platform.AdapterGUIDMap` 用 `GetAdaptersAddresses` 取「网卡名 → GUID」与接口 LUID
（毫秒级，无子进程）。

删除规则（`internal/platform/tun_windows.go`）：

1. 只考虑本应用写入配置的名字；`Meta` 永远不在删除名单里。
2. 只删除 PnP 实例 ID 带合法 GUID 的设备；`ROOT\WINTUN\0000` 这类没有身份的设备不动。
3. 设备绑定了活动接口（LUID 非零）时不删除——那说明有进程正在用它。
4. 枚举失败时拒绝删除，而不是当成「没有设备」。

> 曾经按地址 `198.18.0.1` 匹配，这是错的：`198.18.0.0/15` 是共享的保留测试段，
> 虚拟机、Hyper-V 和其它代理客户端也会用，可能把别人的网卡当成自己的。已移除。

> 你可能会在「网络连接」旧界面看到 `本地连接 N`——那是设备的**描述**，
> 而网卡名（`GetAdaptersAddresses` / `net.Interfaces` 报告的）仍然是 `myclash`。

## 自定义网卡名

TUN 页的「网卡名」可以改。保存前会校验（`validateTunDevice`）：

- 非空、≤32 字符
- 不含 `\ / : * ? " < > |`
- 首尾无空格、无控制字符
- 不与系统常见网卡同名（WLAN、以太网、蓝牙网络连接…）

改名后 GUID 随之改变，旧设备会成为孤儿；关闭 TUN 或退出时会按旧名清理。

## TUN 失败时的行为

- **不擅自改系统代理**：只在用户明确开启时才接管网络。
- 界面显示“未生效（没有虚拟网卡）”，并在诊断里给出原因。
- 日志里有 mihomo 的原始报错（`Start TUN listening error: ...`）。

早期版本失败时会自动切到系统代理并显示“已回退”，对 TUN 用户来说这是错的：
他要的是 TUN，不是“偷偷换成代理”。

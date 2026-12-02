# myclash

MyGo 原生 UI + 内嵌 mihomo（`github.com/metacubex/mihomo`）的 Windows/macOS/Linux 代理客户端。
一个可执行文件，一个进程：界面、内核、托盘、系统代理与 TUN 全部在同一进程内。

## 文档索引

| 文件 | 内容 |
|---|---|
| [01-architecture.md](01-architecture.md) | 真实的进程/包结构、内核宿主、启停与提权模型 |
| [02-config.md](02-config.md) | Profile、覆写链、Runtime 生成、持久化位置 |
| [03-tun.md](03-tun.md) | TUN 与 wintun 的生命周期、管理员权限的取得方式 |
| [04-lifecycle.md](04-lifecycle.md) | 单实例、托盘、关闭/退出、僵死进程的处理 |
| [05-build.md](05-build.md) | 构建、打包、版本号、清单文件 |

## 一句话原则

- **一个进程**：不拆 GUI 与内核，TUN 靠程序自身提权。
- **网络优先正确**：系统代理只在真正能通外网时才接管；退出或失败时恢复原状。
- **不擅自改机器**：只在用户明确开启 TUN 时创建虚拟网卡，关闭或退出时删除。

## 快速开始

```bash
go tool mygo dev      # 开发
go tool mygo build    # 构建（输出到 build/）
go test ./internal/...
```

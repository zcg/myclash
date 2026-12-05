# AGENTS.md

本文件由 rpi 在每次会话开始时自动加载，请勿删除。

## 命名约定（重要）

- 我们使用的 agent/CLI 叫 **rpi**，**不是 `pi`，也不是原版 pi**。
- 无论文档、代码、提交信息还是对话回复中，指代本工具时一律写 **rpi**。
- 注意区分：
  - `~/.rpi/` —— rpi 本体目录（agent、sessions、extensions、skills）。
  - `~/.pi/` —— 生态遗留目录（memory、agent 等）。它是历史包路径，**不代表 CLI 叫 pi**。
  - `pi-*` / `@scope/pi-*` —— 仅是可复用的 npm 生态包名，属于命名遗留，不改变 CLI 名称。
- 项目内 `.rpi/` 才是本项目的 rpi 运行时数据（sessions、optchat、资源租约）。

## 本项目执行环境（已实测，2026-12-02）

- 平台：Windows 10.0.26340，64 位，主机 `CODE01V2`，用户 `zcg`。
- 默认 shell：**PowerShell 7.6.10 Core**，路径 `C:\Program Files\PowerShell\7\pwsh.exe`（见 `~/.rpi/agent/settings.json` 的 `shellPath`）。
- 这是 **Windows 原生开发环境**，命令一律走 **pwsh**。
- **`bash` 工具由 pwsh 解析**：命令按 PowerShell 语法执行，POSIX 命令（`uname`/`head`/`wc`/`ls -la`/`id`/管道）不可用。
  - 处理文件与文本请直接用 `powershell` 工具。
  - 需要 POSIX 工具（`sed`/`awk`/管道）时，调用**本机原生 Git Bash** 全路径：
    `D:\Applications\Scoop\apps\git\current\bin\bash.exe`（已验证可用）。
  - **不使用 WSL，不主动进 WSL**：裸写 `bash` 会落到 WSL 的 arch 发行版，禁止这样写；`wsl -d kiri` 内无 bash。

## 工具链版本

| 工具 | 版本 / 路径 |
| --- | --- |
| Go | 1.27.3 windows/amd64，`D:\goup\current\bin\go.exe` |
| Node / npm | v26.13.1 / 11.20.0，`C:\Users\zcg\.vite-plus\bin` |
| Python | 3.15.2（Scoop） |
| git | `D:\Applications\Scoop\apps\git\current\bin\git.exe` |
| cargo | `D:\Rust\cargo\bin\cargo.exe` |
| rg / curl | 均可用 |

## 项目

- Go 模块 `myclash`，`go 1.27.3`，默认分支 `main`。
- 主要目录：`internal/`、`build/`、`packaging/`、`winres/`、`resources/`、`docs/`、`ref/`。
- 术语表见 `GLOSSARY.md`。

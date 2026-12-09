; Run before the installer copies files. A previous build can still hold the
; exe (and the single-instance lock) after its tray icon is gone. The first
; attempt is unelevated so normal upgrades are silent; if it is denied because
; an older instance is running as administrator, ask Windows to elevate just
; this taskkill call.
!include "LogicLib.nsh"

!macro customInit
  nsExec::ExecToStack 'taskkill /F /IM myclash.exe'
  Pop $0
  ${If} $0 != "0"
    ExecShell "runas" "$SYSDIR\taskkill.exe" "/F /IM myclash.exe"
    Sleep 2500
  ${EndIf}
!macroend

; The app registers a Task Scheduler logon task when "登录时启动" is on
; (a Run entry would start it without the administrator token this app needs).
; Updates replace files without running the installer, so the task survives
; them; an uninstall must remove it.
!macro customUnInstall
  nsExec::ExecToStack 'schtasks /Delete /F /TN "myclash"'
  Pop $0
!macroend

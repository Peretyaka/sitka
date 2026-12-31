; The service sitkad runs as the system and does not depend on the app.

!macro NSIS_HOOK_PREINSTALL
  nsExec::Exec 'net stop sitkad' ; its files are about to be replaced
  Pop $0
!macroend

!macro NSIS_HOOK_POSTINSTALL
  ; Fails if this is an upgrade, then the next command sets the new path.
  nsExec::Exec 'sc create sitkad start= auto binPath= "\"$INSTDIR\sitkad.exe\"" DisplayName= "Sitka"'
  Pop $0
  nsExec::Exec 'sc config sitkad start= auto depend= Tcpip binPath= "\"$INSTDIR\sitkad.exe\""'
  Pop $0
  nsExec::Exec 'sc description sitkad "Keeps the WireGuard networks of Sitka connected."'
  Pop $0
  nsExec::Exec 'sc failure sitkad reset= 3600 actions= restart/2000/restart/10000/restart/60000'
  Pop $0
  ; Lets other devices connect directly instead of through the relay.
  nsExec::Exec 'netsh advfirewall firewall delete rule name="Sitka"'
  Pop $0
  nsExec::Exec 'netsh advfirewall firewall add rule name="Sitka" dir=in action=allow protocol=udp program="$INSTDIR\sitkad.exe"'
  Pop $0
  nsExec::Exec 'net start sitkad'
  Pop $0
  ${If} $0 != 0
    MessageBox MB_OK|MB_ICONEXCLAMATION "The Sitka service did not start. See sitkad.log in %ProgramData%\Sitka." /SD IDOK
  ${EndIf}
!macroend

; Accounts and keys stay in %ProgramData%\Sitka.
!macro NSIS_HOOK_PREUNINSTALL
  nsExec::Exec 'net stop sitkad'
  Pop $0
  nsExec::Exec '"$INSTDIR\sitkad.exe" -distrust' ; certificates of organizations
  Pop $0
  nsExec::Exec 'sc delete sitkad'
  Pop $0
  nsExec::Exec 'netsh advfirewall firewall delete rule name="Sitka"'
  Pop $0
!macroend

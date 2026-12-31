; The Windows setup for Heard That, built with NSIS (makensis) on Linux or Windows.
; It installs for the current user only, so it needs no administrator rights:
;   %LOCALAPPDATA%\Programs\Heard That
; Start menu shortcut, optional desktop shortcut, and an entry in Settings > Apps.
;
;   makensis -DVERSION=1.1.0 -DSRC=<folder with "Heard That.exe" and engine\> -DOUT=<setup.exe> installer.nsi
;
; Silent:   HeardThat-Setup-Windows-x64.exe /S [/NODESKTOP] [/D=C:\other\folder]
; Remove:   "%LOCALAPPDATA%\Programs\Heard That\Uninstall.exe" /S

Unicode true
SetCompressor /SOLID lzma
ManifestDPIAware true
RequestExecutionLevel user

!ifndef VERSION
  !error "Pass -DVERSION=x.y.z"
!endif
!ifndef SRC
  !error "Pass -DSRC=folder"
!endif
!ifndef OUT
  !define OUT "HeardThat-Setup-Windows-x64.exe"
!endif

; ---- Code signing: build.sh passes -DSIGN="<command>" when SIGN_COMMAND is set.
; ---- The command gets the file to sign as its last argument; it signs the
; ---- uninstaller and the finished setup.
!ifdef SIGN
  !uninstfinalize '${SIGN} "%1"' = 0
  !finalize '${SIGN} "%1"' = 0
!endif

!define NAME "Heard That"
!define EXE "Heard That.exe"
!define PUBLISHER "Heard That contributors"
!define UNINST_KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\HeardThat"

!include "MUI2.nsh"
!include "FileFunc.nsh"
!include "x64.nsh"

Name "${NAME}"
OutFile "${OUT}"
InstallDir "$LOCALAPPDATA\Programs\${NAME}"
InstallDirRegKey HKCU "${UNINST_KEY}" "InstallLocation"
BrandingText "${NAME} ${VERSION}"

VIProductVersion "${VERSION}.0"
VIAddVersionKey "ProductName" "${NAME}"
VIAddVersionKey "FileDescription" "${NAME} Setup"
VIAddVersionKey "FileVersion" "${VERSION}"
VIAddVersionKey "ProductVersion" "${VERSION}"
VIAddVersionKey "LegalCopyright" "${PUBLISHER}"

!define MUI_ICON "../../winres/icon.ico"
!define MUI_UNICON "../../winres/icon.ico"
!define MUI_ABORTWARNING
!define MUI_COMPONENTSPAGE_NODESC
!define MUI_FINISHPAGE_RUN "$INSTDIR\${EXE}"
!define MUI_FINISHPAGE_RUN_TEXT "Open ${NAME} now"

!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_LICENSE "${SRC}/LICENSE"
!insertmacro MUI_PAGE_COMPONENTS
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"


Section "${NAME}" SecApp
  SectionIn RO
  SetOutPath "$INSTDIR"
  ; An older version's files are replaced; what the app has heard is kept elsewhere
  ; (%LOCALAPPDATA%\Heard That) and is never touched by setup.
  RMDir /r "$INSTDIR\engine"
  File "${SRC}/${EXE}"
  File "${SRC}/LICENSE"
  File "${SRC}/THIRD-PARTY-LICENSES.txt"
  SetOutPath "$INSTDIR\engine"
  File /r "${SRC}/engine/*"
  SetOutPath "$INSTDIR"

  WriteUninstaller "$INSTDIR\Uninstall.exe"
  CreateShortcut "$SMPROGRAMS\${NAME}.lnk" "$INSTDIR\${EXE}" "" "$INSTDIR\${EXE}" 0

  WriteRegStr HKCU "${UNINST_KEY}" "DisplayName" "${NAME}"
  WriteRegStr HKCU "${UNINST_KEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${UNINST_KEY}" "Publisher" "${PUBLISHER}"
  WriteRegStr HKCU "${UNINST_KEY}" "DisplayIcon" "$INSTDIR\${EXE},0"
  WriteRegStr HKCU "${UNINST_KEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${UNINST_KEY}" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegStr HKCU "${UNINST_KEY}" "QuietUninstallString" '"$INSTDIR\Uninstall.exe" /S'
  WriteRegDWORD HKCU "${UNINST_KEY}" "NoModify" 1
  WriteRegDWORD HKCU "${UNINST_KEY}" "NoRepair" 1
  ${GetSize} "$INSTDIR" "/S=0K" $0 $1 $2
  IntFmt $0 "0x%08X" $0
  WriteRegDWORD HKCU "${UNINST_KEY}" "EstimatedSize" "$0"
SectionEnd

Section "Desktop shortcut" SecDesktop
  CreateShortcut "$DESKTOP\${NAME}.lnk" "$INSTDIR\${EXE}" "" "$INSTDIR\${EXE}" 0
SectionEnd

Function .onInit
  ${IfNot} ${RunningX64}
    MessageBox MB_ICONSTOP "${NAME} needs 64-bit Windows 10 or 11." /SD IDOK
    Abort
  ${EndIf}
  ; /NODESKTOP leaves the desktop shortcut out of a silent install.
  ${GetParameters} $0
  ClearErrors
  ${GetOptions} $0 "/NODESKTOP" $1
  ${IfNot} ${Errors}
    SectionSetFlags ${SecDesktop} 0
  ${EndIf}
FunctionEnd

Section "Uninstall"
  Delete "$SMPROGRAMS\${NAME}.lnk"
  Delete "$DESKTOP\${NAME}.lnk"
  Delete "$INSTDIR\${EXE}"
  Delete "$INSTDIR\LICENSE"
  Delete "$INSTDIR\THIRD-PARTY-LICENSES.txt"
  RMDir /r "$INSTDIR\engine"
  Delete "$INSTDIR\Uninstall.exe"
  RMDir "$INSTDIR"
  DeleteRegKey HKCU "${UNINST_KEY}"
  ; What the app heard stays in %LOCALAPPDATA%\Heard That, as the README says.
SectionEnd

; Inno Setup 6 Windows one-click installer script for 沐小葵桌宠 (muxiaokui-pet)
; Note: Saved as UTF-8 with BOM so Chinese filenames/shortcuts render cleanly on any Windows locale.

#ifndef MyAppVersion
  #define MyAppVersion "0.1.0"
#endif
#ifndef SourceDir
  #define SourceDir "..\dist\studio-app"
#endif
#ifndef OutputDir
  #define OutputDir "..\dist\release"
#endif
#ifndef OutputBaseFilename
  #define OutputBaseFilename "muxiaokui-pet-setup-" + MyAppVersion + "-windows-x64"
#endif

[Setup]
AppId={{8E9A3F4C-5B21-4D87-A12E-6F3C9B4D2018}
AppName=沐小葵桌宠
AppVersion={#MyAppVersion}
AppVerName=沐小葵桌宠 {#MyAppVersion}
AppPublisher=神钥
AppPublisherURL=https://github.com/godkey1314/muxiaokui-pet
AppSupportURL=https://github.com/godkey1314/muxiaokui-pet/issues
; Portable data architecture: default to user-writable LocalAppData so no admin rights are required.
PrivilegesRequired=lowest
#if VER >= EncodeVer(6, 7, 0)
; Prevent [Run] postinstall child processes from inheriting Windows RedirectionGuard,
; which otherwise blocks uv non-admin NTFS Python junctions with os error 448.
RedirectionGuard=no
#endif
DefaultDirName={localappdata}\Programs\MuXiaoKuiPet
DefaultGroupName=沐小葵桌宠
DisableProgramGroupPage=yes
DisableDirPage=no
AllowNoIcons=yes
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
OutputDir={#OutputDir}
OutputBaseFilename={#OutputBaseFilename}
SetupIconFile=..\backend\resources\icons\desktop.ico
UninstallDisplayIcon={app}\沐小葵桌宠.exe
Compression=lzma2/max
SolidCompression=yes
WizardStyle=modern
CloseApplications=yes
RestartApplications=no

[Languages]
Name: "default"; MessagesFile: "compiler:Default.isl"

[Tasks]
Name: "desktopicon"; Description: "创建桌面快捷方式（沐小葵桌宠与管理后台）"; GroupDescription: "快捷方式:"

[Files]
Source: "{#SourceDir}\*"; DestDir: "{app}"; Flags: ignoreversion recursesubdirs createallsubdirs

[Icons]
Name: "{autoprograms}\沐小葵桌宠\沐小葵桌宠"; Filename: "{app}\沐小葵桌宠.exe"
Name: "{autoprograms}\沐小葵桌宠\沐小葵桌宠后台"; Filename: "{app}\沐小葵桌宠后台.exe"
Name: "{autoprograms}\沐小葵桌宠\使用说明"; Filename: "{app}\使用说明.txt"
Name: "{autoprograms}\沐小葵桌宠\卸载 沐小葵桌宠"; Filename: "{uninstallexe}"
Name: "{autodesktop}\沐小葵桌宠"; Filename: "{app}\沐小葵桌宠.exe"; Tasks: desktopicon
Name: "{autodesktop}\沐小葵桌宠后台"; Filename: "{app}\沐小葵桌宠后台.exe"; Tasks: desktopicon

[Run]
Filename: "{app}\沐小葵桌宠.exe"; Description: "立即启动 沐小葵桌宠"; Flags: nowait postinstall skipifsilent

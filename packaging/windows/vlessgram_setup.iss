#define MyAppShortName "VlessGram"
#define MyAppName "VlessGram Desktop"
#define MyAppPublisher "VlessGram Project"
#define MyAppURL "https://github.com/XesteRR76/VlessGram"
#define MyAppExeName "Telegram.exe"
#define MyAppId "A6D4C2B1-9E15-4D83-8C4F-91E5567A0001"
#ifndef MyAppVersion
  #define MyAppVersion "7.5.1"
#endif
#ifndef ReleasePath
  #error "Define /DReleasePath=<path-to-build-out-Release>"
#endif
#ifndef VlessCoreDll
  #error "Define /DVlessCoreDll=<path-to-vlesscore.dll>"
#endif
#ifndef DesktopRoot
  #define DesktopRoot "..\..\desktop"
#endif
#ifndef OutputDirPath
  #define OutputDirPath ReleasePath
#endif
#define ArchModulesFolder "x64"
#define ModulesFolder "modules\" + ArchModulesFolder
#define CurrentYear GetDateTimeString('yyyy','','')

[Setup]
AppId={{{#MyAppId}}
AppName={#MyAppName}
AppVersion={#MyAppVersion}
AppCopyright={#MyAppPublisher} {#CurrentYear}
AppPublisher={#MyAppPublisher}
AppPublisherURL={#MyAppURL}
AppSupportURL={#MyAppURL}
AppUpdatesURL={#MyAppURL}
DefaultDirName={userappdata}\{#MyAppName}
DefaultGroupName={#MyAppName}
AllowNoIcons=yes
OutputDir={#OutputDirPath}
OutputBaseFilename=VlessGram-Windows-x86_64-Setup
SetupIconFile={#DesktopRoot}\Telegram\Resources\art\icon256.ico
UninstallDisplayName={#MyAppName}
UninstallDisplayIcon={app}\{#MyAppExeName}
Compression=lzma
SolidCompression=yes
DisableStartupPrompt=yes
PrivilegesRequired=lowest
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
VersionInfoVersion={#MyAppVersion}.0
CloseApplications=force
DisableDirPage=no
DisableProgramGroupPage=no
WizardStyle=modern
#ifdef EnableSignTool
SignTool=sha256
#endif

[Languages]
Name: "english"; MessagesFile: "compiler:Default.isl"
Name: "ru";      MessagesFile: "compiler:Languages\Russian.isl"

[Tasks]
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; GroupDescription: "{cm:AdditionalIcons}"

[Registry]
Root: HKCU; Subkey: "Software\Classes\vless"; ValueType: string; ValueName: ""; ValueData: "URL:VLESS Link"; Flags: uninsdeletekey
Root: HKCU; Subkey: "Software\Classes\vless"; ValueType: string; ValueName: "URL Protocol"; ValueData: ""
Root: HKCU; Subkey: "Software\Classes\vless\shell\open\command"; ValueType: string; ValueName: ""; ValueData: """{app}\{#MyAppExeName}"" -workdir ""{userappdata}\{#MyAppName}"" -- ""%1"""

[Files]
Source: "{#ReleasePath}\{#MyAppExeName}"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#VlessCoreDll}"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#ReleasePath}\Updater.exe"; DestDir: "{app}"; Flags: ignoreversion skipifsourcedoesntexist
Source: "{#ReleasePath}\{#ModulesFolder}\TelegramWidgetHelper.exe"; DestDir: "{app}\{#ModulesFolder}"; Flags: ignoreversion skipifsourcedoesntexist
Source: "{#ReleasePath}\{#ModulesFolder}\d3d\d3dcompiler_47.dll"; DestDir: "{app}\{#ModulesFolder}\d3d"; Flags: ignoreversion skipifsourcedoesntexist

[Icons]
Name: "{group}\{#MyAppShortName}"; Filename: "{app}\{#MyAppExeName}"
Name: "{group}\{cm:UninstallProgram,{#MyAppShortName}}"; Filename: "{uninstallexe}"
Name: "{userdesktop}\{#MyAppShortName}"; Filename: "{app}\{#MyAppExeName}"; Tasks: desktopicon

[Run]
Filename: "{app}\{#MyAppExeName}"; Description: "{cm:LaunchProgram,{#StringChange(MyAppShortName, '&', '&&')}}"; Flags: nowait postinstall skipifsilent

[UninstallDelete]
Type: files; Name: "{app}\data"
Type: files; Name: "{app}\data_config"
Type: filesandordirs; Name: "{app}\DebugLogs"
Type: filesandordirs; Name: "{app}\tdata"
Type: filesandordirs; Name: "{app}\tcache"
Type: filesandordirs; Name: "{app}\tdumps"
Type: filesandordirs; Name: "{app}\modules"
Type: dirifempty; Name: "{app}"

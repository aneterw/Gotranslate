; GoTranslate v0.7.1 — Inno Setup installation script
; Build: & "C:\Users\Aneter-MiniPC\AppData\Local\Programs\Inno Setup 6\ISCC.exe" installer\GoTranslate.iss
#define MyAppName "GoTranslate"
#define MyAppVersion "0.7.1"
#define MyAppExe "gotranslate.exe"
#define MyAppPublisher "aneterw"
#define MyAppURL "https://github.com/aneterw/Gotranslate"

[Setup]
AppId={{8A5C4B21-3F6D-4E7A-9B2C-0D1E2F3A4B5C}
AppName={#MyAppName}
AppVersion={#MyAppVersion}
AppPublisher={#MyAppPublisher}
AppPublisherURL={#MyAppURL}
AppSupportURL={#MyAppURL}
DefaultDirName={autopf}\GoTranslate
DefaultGroupName=GoTranslate
DisableDirPage=auto
LicenseFile=..\LICENSE.md
OutputDir=output
OutputBaseFilename=GoTranslate-Setup-{#MyAppVersion}
Compression=lzma2/max
SolidCompression=yes
ArchitecturesInstallIn64BitMode=x64
WizardStyle=modern
PrivilegesRequired=admin
PrivilegesRequiredOverridesAllowed=dialog
SetupIconFile=..\icon\icon.ico

[Tasks]
Name: desktopicon; Description: "Create desktop shortcut"; GroupDescription: "Shortcut options:"

[Files]
Source: "..\dist\{#MyAppExe}"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\icon\icon.ico"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{group}\GoTranslate"; Filename: "{app}\{#MyAppExe}"; WorkingDir: "{app}"
Name: "{group}\Uninstall GoTranslate"; Filename: "{app}\unins000.exe"
Name: "{autodesktop}\GoTranslate"; Filename: "{app}\{#MyAppExe}"; WorkingDir: "{app}"; Tasks: desktopicon

[Run]
Filename: "{app}\{#MyAppExe}"; Description: "Run GoTranslate"; Flags: nowait postinstall skipifsilent

[UninstallDelete]
; Do NOT delete %APPDATA% user data; only clean the install directory
Type: files; Name: "{app}\{#MyAppExe}"
Type: files; Name: "{app}\icon.ico"

; Inno Setup script. The workflow puts everything in packaging\win first.
#ifndef AppVersion
  #define AppVersion "1.0.0"
#endif
[Setup]
AppId={{6B0D1E57-3C1B-4E0E-9C55-5265666C6563}
AppName=ReflectTether
AppVersion={#AppVersion}
AppPublisher=HandyFox
AppPublisherURL=https://github.com/HandyFox/easytether-
DefaultDirName={autopf}\ReflectTether
DisableProgramGroupPage=yes
DisableDirPage=yes
PrivilegesRequired=admin
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
MinVersion=10.0
OutputDir=..\dist
OutputBaseFilename=ReflectTether-Setup
SetupIconFile=reflecttether.ico
UninstallDisplayIcon={app}\reflecttether.ico
WizardStyle=modern
[Files]
Source: "win\*"; DestDir: "{app}"; Flags: recursesubdirs ignoreversion
Source: "reflecttether.ico"; DestDir: "{app}"
[Icons]
Name: "{autoprograms}\ReflectTether"; Filename: "{app}\ReflectTether.exe"; IconFilename: "{app}\reflecttether.ico"
Name: "{autodesktop}\ReflectTether"; Filename: "{app}\ReflectTether.exe"; IconFilename: "{app}\reflecttether.ico"
[Run]
Filename: "{app}\ReflectTether.exe"; Description: "Open ReflectTether"; Flags: postinstall nowait skipifsilent runasoriginaluser
[UninstallRun]
Filename: "{sys}\taskkill.exe"; Parameters: "/f /im ReflectTether.exe"; Flags: runhidden; RunOnceId: "stop"
Filename: "{app}\adb\adb.exe"; Parameters: "kill-server"; Flags: runhidden; RunOnceId: "adb"
Filename: "{sys}\netsh.exe"; Parameters: "wlan delete profile name=ReflectTether"; Flags: runhidden; RunOnceId: "wifi"
[UninstallDelete]
Type: filesandordirs; Name: "{commonappdata}\ReflectTether"

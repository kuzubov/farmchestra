; Inno Setup script for the Farmchestra Windows installer.
; Built by GitHub Actions (.github/workflows/release.yml):
;   iscc /DAppVersion=1.2.3-rc1 /DNumVersion=1.2.3 /DSourceDir=<folder with the signed exes> /DOutputDir=<out> build\windows\farmchestra.iss
;
; Installs for the current user (no administrator rights needed) into %LOCALAPPDATA%\Programs\Farmchestra.
; Nothing is changed in the system without the user's choice: "Start with Windows" is an unchecked option.
; The farm data (config and data folder in %LOCALAPPDATA%\Farmchestra) is kept on uninstall unless the
; user asks to delete it.

#ifndef AppVersion
  #define AppVersion "0.0.0"
#endif
#ifndef NumVersion
  #define NumVersion "0.0.0"
#endif
#ifndef SourceDir
  #define SourceDir "..\..\dist"
#endif
#ifndef OutputDir
  #define OutputDir "..\..\dist\installer"
#endif

[Setup]
AppId={{7381A22A-4B9D-4EDC-85D0-1BBA68964361}
AppName=Farmchestra
AppVersion={#AppVersion}
AppVerName=Farmchestra {#AppVersion}
AppPublisher=Farmchestra
AppPublisherURL=https://kuzubov.github.io/farmchestra/
AppSupportURL=https://github.com/kuzubov/farmchestra/issues
AppUpdatesURL=https://github.com/kuzubov/farmchestra/releases
AppCopyright=Copyright (C) 2026 The Farmchestra authors
VersionInfoVersion={#NumVersion}
VersionInfoProductName=Farmchestra
VersionInfoProductVersion={#NumVersion}
VersionInfoProductTextVersion={#AppVersion}
VersionInfoDescription=Farmchestra installer
VersionInfoCompany=Farmchestra
DefaultDirName={autopf}\Farmchestra
DefaultGroupName=Farmchestra
DisableProgramGroupPage=yes
PrivilegesRequired=lowest
PrivilegesRequiredOverridesAllowed=dialog
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
MinVersion=10.0
LicenseFile=..\..\LICENSE
OutputDir={#OutputDir}
OutputBaseFilename=Farmchestra-{#AppVersion}-setup
SetupIconFile=farmchestra.ico
UninstallDisplayIcon={app}\farmchestra.exe
UninstallDisplayName=Farmchestra
Compression=lzma2/max
SolidCompression=yes
WizardStyle=modern
CloseApplications=no
RestartApplications=no

[Languages]
Name: "english"; MessagesFile: "compiler:Default.isl"

[Tasks]
Name: "desktopicon"; Description: "Create a desktop shortcut"; GroupDescription: "Shortcuts:"
Name: "autostart"; Description: "Start Farmchestra when I sign in to Windows (the farm server keeps running in the background)"; GroupDescription: "Start:"; Flags: unchecked

[Files]
Source: "{#SourceDir}\farmchestra.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#SourceDir}\farmchestra-server.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\..\LICENSE"; DestDir: "{app}"; DestName: "LICENSE.txt"; Flags: ignoreversion
Source: "..\..\THIRD_PARTY_NOTICES.md"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\..\README.md"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\..\CHANGELOG.md"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{group}\Farmchestra"; Filename: "{app}\farmchestra.exe"; Comment: "Start the Farmchestra print farm server"
Name: "{group}\Farmchestra web page"; Filename: "http://localhost:8080/"
Name: "{group}\Uninstall Farmchestra"; Filename: "{uninstallexe}"
Name: "{autodesktop}\Farmchestra"; Filename: "{app}\farmchestra.exe"; Comment: "Start the Farmchestra print farm server"; Tasks: desktopicon

[Registry]
Root: HKCU; Subkey: "Software\Microsoft\Windows\CurrentVersion\Run"; ValueType: string; ValueName: "Farmchestra"; ValueData: """{app}\farmchestra.exe"""; Flags: uninsdeletevalue; Tasks: autostart

[Run]
Filename: "{app}\farmchestra.exe"; Description: "Start Farmchestra now"; Flags: nowait postinstall skipifsilent

[UninstallRun]
Filename: "{app}\farmchestra.exe"; Parameters: "-stop"; RunOnceId: "StopFarm"; Flags: waituntilterminated runhidden

[Code]
// Before files are replaced: close the running tray and stop the server cleanly.
function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  Code: Integer;
  Exe: String;
begin
  Result := '';
  Exe := ExpandConstant('{app}\farmchestra.exe');
  if FileExists(Exe) then
    Exec(Exe, '-stop', '', SW_HIDE, ewWaitUntilTerminated, Code);
end;

// After uninstalling: remove "Start with Windows" (also when it was turned on from the tray menu)
// and offer to delete the farm data in the default place.
procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
var
  DataDir, RunCmd: String;
begin
  if CurUninstallStep = usPostUninstall then
  begin
    // Only when it starts this copy: another copy of Farmchestra keeps its own.
    if RegQueryStringValue(HKEY_CURRENT_USER, 'Software\Microsoft\Windows\CurrentVersion\Run', 'Farmchestra', RunCmd) and
       (Pos(Lowercase(ExpandConstant('{app}\farmchestra.exe')), Lowercase(RunCmd)) > 0) then
      RegDeleteValue(HKEY_CURRENT_USER, 'Software\Microsoft\Windows\CurrentVersion\Run', 'Farmchestra');
    DataDir := ExpandConstant('{localappdata}\Farmchestra');
    if DirExists(DataDir) and not UninstallSilent then
    begin
      if MsgBox('Farmchestra is removed. Your farm data (printers, projects, history, settings) is kept in:' + #13#10 +
                DataDir + #13#10#13#10 +
                'Delete the farm data too? This cannot be undone.' + #13#10 +
                '(A data folder you moved to another place in Settings is not touched.)',
                mbConfirmation, MB_YESNO or MB_DEFBUTTON2) = IDYES then
        DelTree(DataDir, True, True, True);
    end;
  end;
end;

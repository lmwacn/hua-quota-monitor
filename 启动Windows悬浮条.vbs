Option Explicit
Dim shell, fs, root, app
Set shell = CreateObject("Shell.Application")
Set fs = CreateObject("Scripting.FileSystemObject")
root = fs.GetParentFolderName(WScript.ScriptFullName)
app = fs.BuildPath(root, "Tide.exe")
If Not fs.FileExists(app) Then app = fs.BuildPath(root, "dist\Tide.exe")
If Not fs.FileExists(app) Then
    MsgBox "Extract Tide.exe into this folder or its dist subfolder first.", 48, "Tide"
    WScript.Quit 2
End If
On Error Resume Next
shell.ShellExecute app, "", root, "open", 1
If Err.Number <> 0 Then
    MsgBox Err.Description, 48, "Tide"
    WScript.Quit 1
End If

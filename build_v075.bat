@echo off
cd /d L:\Projects\GoTranslate
"C:\Users\Aneter-MiniPC\AppData\Local\Programs\Inno Setup 6\ISCC.exe" installer\GoTranslate.iss
echo ISCC_EXIT_CODE=%ERRORLEVEL%
dir installer\output

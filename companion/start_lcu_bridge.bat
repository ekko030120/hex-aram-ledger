@echo off
chcp 65001 >nul
title 海克斯大乱斗 · Windows LCU 自动推数伴侣
echo ============================================================
echo   海克斯大乱斗 · Windows LCU 战绩自动推送伴侣
echo   (支持公网 HTTPS 域名直推 + 国服 WeGame 三通道凭证发现)
echo ============================================================
echo.

set DEFAULT_SERVER=%HEX_ARAM_SERVER%
if "%DEFAULT_SERVER%"=="" set DEFAULT_SERVER=https://hd.thewzy.com

set /p SERVER_URL=请输入云端站点域名 [直接回车默认 %DEFAULT_SERVER%]: 
if "%SERVER_URL%"=="" set SERVER_URL=%DEFAULT_SERVER%

set /p ROOM_CODE=请输入云端房间码 (例如 ABCDEF): 
if "%ROOM_CODE%"=="" (
  echo [错误] 房间码不能为空！
  pause
  exit /b 1
)

set /p ROOM_PIN=请输入房间编辑口令 PIN [若无口令直接回车]: 

echo.
echo 正在启动 LCU 战绩监听并推送至 %SERVER_URL% ... (按 Ctrl+C 退出)
if "%ROOM_PIN%"=="" (
  python "%~dp0lcu_bridge.py" --server "%SERVER_URL%" --room "%ROOM_CODE%"
) else (
  python "%~dp0lcu_bridge.py" --server "%SERVER_URL%" --room "%ROOM_CODE%" --pin "%ROOM_PIN%"
)
pause

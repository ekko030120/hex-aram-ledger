#!/usr/bin/env python3
"""
海克斯大乱斗 · Windows 本机 LCU 战绩自动推送伴侣工具
================================================================
零第三方依赖（仅使用 Python 3 标准库），支持：
1. 三通道 LCU 凭证发现（适配国服 WeGame 0 字节 lockfile 与高权限场景）：
   - 通道 1：优先读取指定或常见 Riot / 腾讯 WeGame 安装目录下的 lockfile；
   - 通道 2：当 lockfile 缺失或为 0 字节时，自动读取 LeagueClientUx.exe 命令行参数
             （优先 PowerShell Get-CimInstance，备选 wmic）提取 --app-port 与 --remoting-auth-token；
   - 通道 3：当 WeGame 以管理员权限运行导致命令行不可读时，自动回退读取最新
             *_LeagueClientUx.log 头部 64 KB 提取端口与口令（无需 UAC）。
2. 自动监听极地大乱斗 / 海克斯大乱斗 (2400/2450/KIWI) 结算状态并拉取详细战绩
   （依次尝试 eog-stats-block -> gameclient-eog-stats-block -> 直拉 games/{gameId} -> 历史战绩回退）。
3. 自动检测“禁炸局”精确三禁海克斯强化（1025 俯冲轰炸、1310 小丑学院、2032 鲨鱼诱饵）与提前重开 (Remake)。
4. 实时 HTTP POST 推送到多人联机同步服务（/api/rooms/<ROOM_CODE>/ingest），
   或导出本地 JSON 文件（--dump-json）供纯前端离线导入。

用法示例：
  python companion/lcu_bridge.py --server https://hd.thewzy.com --room ABCDEF
  python companion/lcu_bridge.py --server https://hd.thewzy.com --room ABCDEF --pin 1234 --push-latest
  python companion/lcu_bridge.py --server https://hd.thewzy.com --room ABCDEF --demo-push
"""

from __future__ import annotations

import argparse
import base64
import json
import os
import re
import ssl
import subprocess
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
from dataclasses import dataclass
from pathlib import Path
from typing import Any, Callable, Dict, Iterable, List, Optional, Sequence, Tuple

BANNED_HEXTECH_AUGMENTS: Dict[int, Dict[str, str]] = {
    1025: {"apiName": "ARAM_DiveBomber", "cnName": "俯冲轰炸", "tier": "银色"},
    1310: {"apiName": "ARAM_ClownCollege", "cnName": "小丑学院", "tier": "棱彩"},
    2032: {"apiName": "FishBait", "cnName": "鲨鱼诱饵", "tier": "金色"},
}

ARAM_QUEUE_IDS = {450, 720, 721, 4450, 4451, 2400, 2401, 2410, 2450, 3200, 3210, 3220, 3230, 3240, 3270, 3280}
HEXTECH_QUEUE_IDS = {2400, 2401, 2410, 2450, 3240, 3270, 3280}
EMPTY_PUUID = "00000000-0000-0000-0000-000000000000"
UX_LOG_HEAD_MAX_BYTES = 64 * 1024

DEFAULT_LOCKFILE_CANDIDATES = [
    r"C:\Riot Games\League of Legends\lockfile",
    r"D:\Riot Games\League of Legends\lockfile",
    r"C:\WeGameApps\英雄联盟\LeagueClient\lockfile",
    r"D:\WeGameApps\英雄联盟\LeagueClient\lockfile",
    r"E:\WeGameApps\英雄联盟\LeagueClient\lockfile",
    r"F:\WeGameApps\英雄联盟\LeagueClient\lockfile",
    r"C:\WeGameApps\英雄联盟(26)\LeagueClient\lockfile",
    r"D:\WeGameApps\英雄联盟(26)\LeagueClient\lockfile",
    r"E:\WeGameApps\英雄联盟(26)\LeagueClient\lockfile",
    r"F:\WeGameApps\英雄联盟(26)\LeagueClient\lockfile",
    r"C:\WeGame\英雄联盟\LeagueClient\lockfile",
    r"D:\WeGame\英雄联盟\LeagueClient\lockfile",
    r"E:\WeGame\英雄联盟\LeagueClient\lockfile",
    r"F:\WeGame\英雄联盟\LeagueClient\lockfile",
    r"C:\WeGame\英雄联盟(26)\LeagueClient\lockfile",
    r"D:\WeGame\英雄联盟(26)\LeagueClient\lockfile",
    r"E:\WeGame\英雄联盟(26)\LeagueClient\lockfile",
    r"F:\WeGame\英雄联盟(26)\LeagueClient\lockfile",
    r"C:\Program Files\Tencent\英雄联盟\LeagueClient\lockfile",
    r"D:\Program Files\Tencent\英雄联盟\LeagueClient\lockfile",
    r"C:\Program Files (x86)\Tencent\英雄联盟\LeagueClient\lockfile",
]


@dataclass(frozen=True)
class LcuCredentials:
    port: int
    password: str
    protocol: str = "https"
    pid: Optional[int] = None
    source: str = "lockfile"


def parse_lockfile_content(content: str) -> Optional[LcuCredentials]:
    """
    Parses League Client lockfile content:
      processName:pid:port:password:protocol
    Returns None for 0-byte (WeGame quirk) or malformed contents.
    """
    text = (content or "").strip()
    if not text:
        return None
    parts = text.split(":")
    if len(parts) < 5:
        return None
    try:
        pid = int(parts[1])
        port = int(parts[2])
    except ValueError:
        return None
    password = parts[3].strip()
    protocol = parts[4].strip().lower() or "https"
    if port < 1 or port > 65535 or not password:
        return None
    if protocol not in ("http", "https"):
        protocol = "https"
    return LcuCredentials(
        port=port,
        password=password,
        protocol=protocol,
        pid=pid,
        source="lockfile",
    )


def _read_bytes_shared(file_path: Path, max_bytes: Optional[int] = None) -> bytes:
    """
    Reads file bytes with FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE on Windows.
    Python's standard open() omits FILE_SHARE_DELETE on Windows, causing PermissionError
    when LeagueClient.exe holds lockfile with FILE_FLAG_DELETE_ON_CLOSE or rotates active logs.
    """
    if os.name == "nt":
        try:
            import ctypes
            from ctypes import wintypes

            kernel32 = ctypes.WinDLL("kernel32", use_last_error=True)
            CreateFileW = kernel32.CreateFileW
            CreateFileW.argtypes = [
                wintypes.LPCWSTR,
                wintypes.DWORD,
                wintypes.DWORD,
                wintypes.LPVOID,
                wintypes.DWORD,
                wintypes.DWORD,
                wintypes.HANDLE,
            ]
            CreateFileW.restype = wintypes.HANDLE
            ReadFile = kernel32.ReadFile
            ReadFile.argtypes = [
                wintypes.HANDLE,
                wintypes.LPVOID,
                wintypes.DWORD,
                ctypes.POINTER(wintypes.DWORD),
                wintypes.LPVOID,
            ]
            ReadFile.restype = wintypes.BOOL
            CloseHandle = kernel32.CloseHandle
            CloseHandle.argtypes = [wintypes.HANDLE]
            CloseHandle.restype = wintypes.BOOL

            GENERIC_READ = 0x80000000
            SHARE_ALL = 0x00000001 | 0x00000002 | 0x00000004
            OPEN_EXISTING = 3
            FILE_ATTRIBUTE_NORMAL = 0x00000080
            INVALID_HANDLE = wintypes.HANDLE(-1).value

            handle = CreateFileW(
                str(file_path),
                GENERIC_READ,
                SHARE_ALL,
                None,
                OPEN_EXISTING,
                FILE_ATTRIBUTE_NORMAL,
                None,
            )
            if handle == INVALID_HANDLE or handle is None:
                err = ctypes.get_last_error()
                raise ctypes.WinError(err)
            try:
                limit = max_bytes if (max_bytes is not None and max_bytes > 0) else (4 * 1024 * 1024)
                chunks: List[bytes] = []
                total = 0
                buf = ctypes.create_string_buffer(min(4096, limit))
                bytes_read = wintypes.DWORD(0)
                while total < limit:
                    to_read = min(len(buf), limit - total)
                    ok = ReadFile(handle, buf, to_read, ctypes.byref(bytes_read), None)
                    if not ok:
                        if total > 0:
                            break
                        raise ctypes.WinError(ctypes.get_last_error())
                    n = int(bytes_read.value)
                    if n <= 0:
                        break
                    chunks.append(buf.raw[:n])
                    total += n
                return b"".join(chunks)
            finally:
                CloseHandle(handle)
        except OSError:
            raise
        except Exception:
            pass
    with file_path.open("rb") as fh:
        return fh.read(max_bytes) if max_bytes is not None else fh.read()


def read_lockfile(lockfile_path: Path) -> Tuple[Optional[LcuCredentials], str]:
    """
    Attempts to read and parse a single lockfile path.
    Returns (credentials_or_none, diagnostic_reason).
    """
    if not lockfile_path.exists():
        return None, f"not_found:{lockfile_path}"
    try:
        raw_bytes = _read_bytes_shared(lockfile_path, max_bytes=64 * 1024)
    except OSError as exc:
        return None, f"unreadable:{lockfile_path} ({exc})"
    if len(raw_bytes) == 0:
        return None, f"empty_0_bytes:{lockfile_path}"
    creds = parse_lockfile_content(raw_bytes.decode("utf-8", errors="ignore"))
    if creds is None:
        return None, f"malformed:{lockfile_path}"
    return creds, f"ok:{lockfile_path}"


def _decode_windows_output(raw: bytes) -> str:
    if not raw:
        return ""
    for enc in ("utf-8-sig", "utf-8", "gbk", "cp936"):
        try:
            return raw.decode(enc)
        except UnicodeDecodeError:
            continue
    return raw.decode("utf-8", errors="replace")


def parse_lcu_command_line(cmdline: str) -> Optional[LcuCredentials]:
    """
    Extracts --app-port and --remoting-auth-token from LeagueClientUx.exe command line.
    Parses line-by-line so multi-process output never mixes port and token across processes,
    and supports both quoted/unquoted flags and base64 '=' padding in auth tokens.
    """
    if not cmdline or not cmdline.strip():
        return None

    lines = [ln.strip() for ln in cmdline.splitlines() if ln.strip()]
    # Evaluate each process line independently first; fall back to full text only if single line
    candidates = lines if len(lines) > 1 else [cmdline]

    for candidate in candidates:
        port_match = re.search(r'--app-port=["\']?(\d{2,5})["\']?', candidate)
        token_match = re.search(
            r'--remoting-auth-token=["\']?([A-Za-z0-9_\-=+/]+)["\']?', candidate
        )
        if not port_match or not token_match:
            continue

        port = int(port_match.group(1))
        password = token_match.group(1).strip()
        if port < 1 or port > 65535 or not password:
            continue

        pid_match = re.search(r'--app-pid=["\']?(\d+)["\']?', candidate)
        pid = int(pid_match.group(1)) if pid_match else None
        return LcuCredentials(
            port=port,
            password=password,
            protocol="https",
            pid=pid,
            source="process_cmdline",
        )
    return None


def query_windows_ux_command_line() -> str:
    """
    Reads LeagueClientUx.exe command line on Windows without requiring elevation
    (provided LeagueClientUx.exe runs at the same integrity level).
    Uses PowerShell Get-CimInstance first (with UTF-8 console output), falling back to wmic.
    """
    if os.name != "nt":
        return ""

    ps_cmd = [
        "powershell",
        "-NoProfile",
        "-NonInteractive",
        "-Command",
        (
            "[Console]::OutputEncoding = [System.Text.Encoding]::UTF8; "
            "Get-CimInstance Win32_Process -Filter \"Name='LeagueClientUx.exe'\" "
            "| Select-Object -ExpandProperty CommandLine"
        ),
    ]
    try:
        proc = subprocess.run(
            ps_cmd,
            capture_output=True,
            timeout=5,
            check=False,
        )
        out = _decode_windows_output(proc.stdout or b"").strip()
        if out and "--app-port=" in out:
            return out
    except (OSError, subprocess.SubprocessError, UnicodeError):
        pass

    # Fallback for older systems where CIM might be unavailable
    try:
        proc = subprocess.run(
            [
                "wmic",
                "PROCESS",
                "WHERE",
                "name='LeagueClientUx.exe'",
                "GET",
                "commandline",
            ],
            capture_output=True,
            timeout=5,
            check=False,
        )
        out = _decode_windows_output(proc.stdout or b"").strip()
        if out and "--app-port=" in out:
            return out
    except (OSError, subprocess.SubprocessError, UnicodeError):
        pass

    return ""


def is_ux_log_filename(name: str) -> bool:
    lower = (name or "").strip().lower()
    return lower.endswith("_leagueclientux.log") and "-tracing" not in lower


def extract_pid_from_ux_log_name(name: str) -> Optional[int]:
    m = re.search(r"_(\d+)_LeagueClientUx\.log$", (name or "").strip(), flags=re.IGNORECASE)
    if not m:
        return None
    pid = int(m.group(1))
    return pid if pid > 0 else None


def extract_pids_from_ux_log_name(name: str) -> List[int]:
    cleaned = (name or "").strip()
    m = re.search(r"_(\d+)_(\d+)_LeagueClientUx\.log$", cleaned, flags=re.IGNORECASE)
    if m:
        out: List[int] = []
        p2, p1 = int(m.group(2)), int(m.group(1))
        if p2 > 0:
            out.append(p2)
        if p1 > 0 and p1 not in out:
            out.append(p1)
        if out:
            return out
    single = extract_pid_from_ux_log_name(cleaned)
    return [single] if single else []


def parse_all_ux_log_credentials(
    content: str, fallback_pid: Optional[int] = None
) -> List[LcuCredentials]:
    """
    Extracts all unique candidate LCU credentials from the first 64 KB of a `*_LeagueClientUx.log` file,
    prioritizing explicit LCU flags (`--app-port`/`--remoting-auth-token`, never matching `--riotclient-app-port`)
    ahead of generic `https?://riot:<token>@127.0.0.1:<port>` remoting URLs.
    """
    if not content or not content.strip():
        return []

    results: List[LcuCredentials] = []
    seen: set[str] = set()

    def add_cred(port: int, password: str, protocol: str, pid: Optional[int]) -> None:
        if port < 1 or port > 65535 or not password:
            return
        key = f"{port}:{password}"
        if key in seen:
            return
        seen.add(key)
        results.append(
            LcuCredentials(
                port=port,
                password=password,
                protocol=protocol if protocol in ("http", "https") else "https",
                pid=pid or fallback_pid,
                source="ux_log",
            )
        )

    # Priority 1: LCU-specific command-line flags (--app-port + --remoting-auth-token)
    for line in (ln.strip() for ln in content.splitlines() if ln.strip()):
        creds = parse_lcu_command_line(line)
        if creds is not None:
            add_cred(creds.port, creds.password, creds.protocol, creds.pid)
    if not results:
        port_match = re.search(r'--app-port=["\']?(\d{2,5})["\']?', content)
        token_match = re.search(
            r'--remoting-auth-token=["\']?([A-Za-z0-9_\-=+/]+)["\']?', content
        )
        if port_match and token_match:
            pid_match = re.search(r'--app-pid=["\']?(\d+)["\']?', content)
            pid = int(pid_match.group(1)) if pid_match else fallback_pid
            add_cred(
                int(port_match.group(1)),
                token_match.group(1).strip(),
                "https",
                pid,
            )

    # Priority 2: Explicit remoting URLs (collect ALL matches so Riot Client URL never shadows LCU URL)
    pid_match = re.search(r'--app-pid=["\']?(\d+)["\']?', content)
    parsed_pid = int(pid_match.group(1)) if pid_match else fallback_pid
    for url_match in re.finditer(
        r"(https?)://riot:([^@\s\"'<>]+)@127\.0\.0\.1:(\d{2,5})", content
    ):
        proto = url_match.group(1).lower()
        password = url_match.group(2).strip()
        port = int(url_match.group(3))
        add_cred(port, password, proto, parsed_pid)

    return results


def parse_ux_log_content(
    content: str, fallback_pid: Optional[int] = None
) -> Optional[LcuCredentials]:
    all_creds = parse_all_ux_log_credentials(content, fallback_pid=fallback_pid)
    return all_creds[0] if all_creds else None


def extract_install_dir_from_reg_value(raw: str) -> str:
    """Extracts an install directory from a Windows registry value, handling quotes and CLI flags after .exe."""
    s = (raw or "").strip()
    if not s:
        return ""
    if s.startswith('"'):
        end_quote = s.find('"', 1)
        if end_quote > 1:
            s = s[1:end_quote].strip()
        else:
            s = s.strip('"').strip()
    else:
        lower = s.lower()
        idx = lower.find(".exe")
        if idx >= 0:
            s = s[: idx + 4].strip()
    if s.lower().endswith(".exe"):
        return str(Path(s).parent)
    return s


def query_windows_league_pids() -> List[int]:
    """Queries running LeagueClientUx.exe and LeagueClient.exe PIDs without requiring elevation."""
    if os.name != "nt":
        return []
    pids: List[int] = []
    seen: set[int] = set()
    try:
        proc = subprocess.run(
            ["tasklist", "/FO", "CSV", "/NH"],
            capture_output=True,
            timeout=3,
            check=False,
        )
        out = _decode_windows_output(proc.stdout or b"")
        for line in out.splitlines():
            line = line.strip()
            if not line:
                continue
            parts = [p.strip().strip('"') for p in line.split(",")]
            if len(parts) < 2:
                continue
            img = parts[0].lower()
            if img in ("leagueclientux.exe", "leagueclient.exe"):
                try:
                    pid = int(parts[1])
                except ValueError:
                    continue
                if pid > 0 and pid not in seen:
                    seen.add(pid)
                    pids.append(pid)
    except (OSError, subprocess.SubprocessError, UnicodeError):
        pass
    return pids


def discover_windows_install_dirs() -> List[Path]:
    """Discovers LoL install dirs via Tencent Registry keys and RiotClientInstalls.json on Windows."""
    dirs: List[Path] = []
    seen: set[str] = set()

    def add_dir(raw: str) -> None:
        cleaned = (raw or "").strip().rstrip("\\/")
        if not cleaned:
            return
        p = Path(cleaned)
        key = str(p).lower()
        if key not in seen:
            seen.add(key)
            dirs.append(p)
        if p.name.lower() in ("tcls", "game", "leagueclient") and p.parent != p:
            pk = str(p.parent).lower()
            if pk not in seen:
                seen.add(pk)
                dirs.append(p.parent)

    if os.name == "nt":
        try:
            import winreg  # type: ignore[import-not-found]

            for root, subkey, val_name in (
                (winreg.HKEY_CURRENT_USER, r"Software\Tencent\LOL", "InstallPath"),
                (winreg.HKEY_CURRENT_USER, r"Software\Tencent\LOL", "InstallDir"),
                (winreg.HKEY_CURRENT_USER, r"Software\Tencent\LOL", "setup"),
                (winreg.HKEY_LOCAL_MACHINE, r"SOFTWARE\WOW6432Node\Tencent\LOL", "InstallPath"),
                (winreg.HKEY_LOCAL_MACHINE, r"SOFTWARE\Tencent\LOL", "InstallPath"),
                (winreg.HKEY_LOCAL_MACHINE, r"SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall\英雄联盟", "InstallLocation"),
                (winreg.HKEY_LOCAL_MACHINE, r"SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall\英雄联盟", "InstallSource"),
                (winreg.HKEY_LOCAL_MACHINE, r"SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall\英雄联盟", "UninstallString"),
                (winreg.HKEY_LOCAL_MACHINE, r"SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\英雄联盟", "InstallLocation"),
                (winreg.HKEY_LOCAL_MACHINE, r"SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\英雄联盟", "InstallSource"),
                (winreg.HKEY_LOCAL_MACHINE, r"SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\英雄联盟", "UninstallString"),
            ):
                try:
                    with winreg.OpenKey(root, subkey) as key:
                        val, vtype = winreg.QueryValueEx(key, val_name)
                        if vtype in (winreg.REG_SZ, winreg.REG_EXPAND_SZ) and isinstance(val, str):
                            if vtype == winreg.REG_EXPAND_SZ and "%" in val:
                                val = os.path.expandvars(val)
                            cleaned_val = extract_install_dir_from_reg_value(val)
                            add_dir(cleaned_val)
                except OSError:
                    continue
        except ImportError:
            pass

        prog_data = os.environ.get("ProgramData") or r"C:\ProgramData"
        installs_path = Path(prog_data) / "Riot Games" / "RiotClientInstalls.json"
        try:
            if installs_path.is_file():
                doc = json.loads(installs_path.read_text(encoding="utf-8", errors="ignore"))
                assoc = doc.get("associated_client") if isinstance(doc, dict) else None
                if isinstance(assoc, dict):
                    for k in sorted(assoc.keys()):
                        add_dir(str(k))
        except Exception:
            pass

    return dirs


def discover_ux_log_credentials(
    log_dirs: Sequence[Path],
    active_pids: Optional[Sequence[int]] = None,
    probe_fn: Optional[Callable[[LcuCredentials], bool]] = None,
) -> Tuple[Optional[LcuCredentials], List[str]]:
    diagnostics: List[str] = []
    pid_set = {p for p in (active_pids or ()) if p and p > 0}
    candidates: List[Tuple[bool, float, Optional[int], Path]] = []
    seen_files: set[str] = set()
    for directory in log_dirs:
        if not directory.is_dir():
            continue
        try:
            entries = list(directory.iterdir())
        except OSError:
            continue
        for entry in entries:
            if not entry.is_file() or not is_ux_log_filename(entry.name):
                continue
            key = str(entry).lower()
            if key in seen_files:
                continue
            seen_files.add(key)
            try:
                mtime = entry.stat().st_mtime
            except OSError:
                continue
            pids = extract_pids_from_ux_log_name(entry.name)
            pid = pids[0] if pids else None
            pid_matched = any(p in pid_set for p in pids)
            candidates.append((pid_matched, mtime, pid, entry))

    candidates.sort(key=lambda item: (item[0], item[1]), reverse=True)
    seen_creds: set[str] = set()
    for _, _, pid, path in candidates[:10]:
        try:
            head = _read_bytes_shared(path, max_bytes=UX_LOG_HEAD_MAX_BYTES).decode(
                "utf-8", errors="ignore"
            )
        except OSError:
            continue
        for creds in parse_all_ux_log_credentials(head, fallback_pid=pid):
            ckey = f"{creds.port}:{creds.password}"
            if ckey in seen_creds:
                continue
            seen_creds.add(ckey)
            if probe_fn is not None and not probe_fn(creds):
                diagnostics.append(f"ux_log_stale:{path.name}")
                continue
            diagnostics.append(f"ux_log_hit:{path.name}")
            return creds, diagnostics
    return None, diagnostics


def discover_lcu_credentials(
    explicit_lockfile: Optional[str] = None,
    candidate_paths: Optional[Sequence[str]] = None,
    cmdline_provider: Optional[Callable[[], str]] = None,
    probe_fn: Optional[Callable[[LcuCredentials], bool]] = None,
    log_dirs: Optional[Sequence[str]] = None,
    active_pids: Optional[Sequence[int]] = None,
) -> Tuple[Optional[LcuCredentials], List[str]]:
    """
    Three-channel LCU credential discovery:
      1. Try explicit lockfile (if provided) and known lockfile paths.
      2. Fall back to inspecting LeagueClientUx.exe command line.
      3. Fall back to scanning the first 64 KB of newest `*_LeagueClientUx.log`
         (works without UAC even when WeGame runs elevated).
    """
    diagnostics: List[str] = []
    paths_to_check: List[Path] = []
    if explicit_lockfile:
        paths_to_check.append(Path(explicit_lockfile))
    install_dirs: List[Path] = []
    if candidate_paths is None:
        install_dirs = discover_windows_install_dirs()
        for inst_dir in install_dirs:
            for cand_lf in (inst_dir / "lockfile", inst_dir / "LeagueClient" / "lockfile"):
                if cand_lf not in paths_to_check:
                    paths_to_check.append(cand_lf)
    for p in (
        candidate_paths
        if candidate_paths is not None
        else DEFAULT_LOCKFILE_CANDIDATES
    ):
        path_obj = Path(p)
        if path_obj not in paths_to_check:
            paths_to_check.append(path_obj)

    for candidate in paths_to_check:
        creds, reason = read_lockfile(candidate)
        if creds is not None:
            if probe_fn is not None and not probe_fn(creds):
                diagnostics.append(f"stale_lockfile:{candidate}")
                continue
            diagnostics.append(f"lockfile_hit:{candidate}")
            return creds, diagnostics
        if reason.startswith("empty_0_bytes:") or explicit_lockfile:
            diagnostics.append(reason)

    provider = cmdline_provider or query_windows_ux_command_line
    cmdline = provider()
    if cmdline:
        creds = parse_lcu_command_line(cmdline)
        if creds is not None:
            if probe_fn is not None and not probe_fn(creds):
                diagnostics.append("cmdline_unreachable")
            else:
                diagnostics.append("cmdline_fallback_hit")
                return creds, diagnostics
        else:
            diagnostics.append("cmdline_present_but_unparseable")
    else:
        diagnostics.append("cmdline_empty_or_client_not_running")

    resolved_log_dirs: List[Path] = []
    if log_dirs is not None:
        resolved_log_dirs.extend(Path(d) for d in log_dirs)
    elif candidate_paths is None:
        for inst_dir in install_dirs:
            for ld in (
                inst_dir,
                inst_dir / "LeagueClient",
                inst_dir / "Logs" / "LeagueClient Logs",
                inst_dir / "LeagueClient" / "Logs" / "LeagueClient Logs",
                inst_dir / "Game" / "Logs" / "LeagueClient Logs",
            ):
                if ld not in resolved_log_dirs:
                    resolved_log_dirs.append(ld)
        for p in paths_to_check:
            for ld in (
                p.parent,
                p.parent / "Logs" / "LeagueClient Logs",
                p.parent.parent / "Logs" / "LeagueClient Logs",
                p.parent.parent / "Game" / "Logs" / "LeagueClient Logs",
            ):
                if ld not in resolved_log_dirs:
                    resolved_log_dirs.append(ld)
    if resolved_log_dirs:
        log_creds, log_diags = discover_ux_log_credentials(
            resolved_log_dirs, active_pids=active_pids, probe_fn=probe_fn
        )
        diagnostics.extend(log_diags)
        if log_creds is not None:
            return log_creds, diagnostics

    return None, diagnostics


class LcuHttpClient:
    """Minimal stdlib HTTPS client for League Client local REST API (127.0.0.1)."""

    def __init__(self, creds: LcuCredentials, timeout: float = 4.0) -> None:
        self.creds = creds
        self.timeout = timeout
        auth_bytes = f"riot:{creds.password}".encode("utf-8")
        self._auth_header = "Basic " + base64.b64encode(auth_bytes).decode("ascii")
        # LCU binds exclusively to loopback with a local Riot self-signed certificate.
        # Force ProxyHandler({}) so system VPN/Clash/v2rayN proxies never hijack 127.0.0.1.
        self._ssl_ctx = ssl._create_unverified_context()
        self._opener = urllib.request.build_opener(
            urllib.request.ProxyHandler({}),
            urllib.request.HTTPSHandler(context=self._ssl_ctx),
        )

    def get_json(self, endpoint: str) -> Any:
        url = f"{self.creds.protocol}://127.0.0.1:{self.creds.port}{endpoint}"
        req = urllib.request.Request(
            url,
            method="GET",
            headers={
                "Authorization": self._auth_header,
                "Accept": "application/json",
            },
        )
        with self._opener.open(req, timeout=self.timeout) as resp:
            raw = resp.read().decode("utf-8", errors="replace")
            return json.loads(raw) if raw.strip() else None


def _safe_int(val: Any) -> int:
    try:
        n = int(round(float(val)))
        return n if n >= 0 else 0
    except (TypeError, ValueError):
        return 0


def _detect_banned_augments(
    summoner_name: str, augment_ids: Iterable[int]
) -> List[Dict[str, Any]]:
    hits: List[Dict[str, Any]] = []
    seen = set()
    for aid in augment_ids:
        if aid in BANNED_HEXTECH_AUGMENTS and aid not in seen:
            seen.add(aid)
            hits.append(
                {
                    "summonerName": summoner_name,
                    "augmentId": aid,
                    "cnName": BANNED_HEXTECH_AUGMENTS[aid]["cnName"],
                }
            )
    return hits


def _clean_puuid(val: Any) -> str:
    s = str(val or "").strip()
    return "" if not s or s == EMPTY_PUUID else s


def unwrap_eog_payload(raw: Dict[str, Any]) -> Dict[str, Any]:
    if not isinstance(raw, dict):
        return {}
    sb = raw.get("statsBlock")
    if not isinstance(sb, dict):
        return raw
    merged = dict(raw)
    for k, v in sb.items():
        if k not in merged or merged[k] in (None, "", 0, []):
            merged[k] = v
    sb_players = sb.get("players") if isinstance(sb.get("players"), list) else raw.get("players")
    if not merged.get("teams") and isinstance(sb_players, list):
        by_team: Dict[int, List[Dict[str, Any]]] = {}
        for pl in sb_players:
            if isinstance(pl, dict):
                tid = _safe_int(pl.get("teamId", 0)) or 100
                by_team.setdefault(tid, []).append(pl)
        merged["teams"] = [
            {"teamId": tid, "players": plist}
            for tid, plist in sorted(by_team.items())
        ]
    elif isinstance(merged.get("teams"), list) and isinstance(sb_players, list):
        aug_by_puuid: Dict[str, List[Any]] = {}
        aug_by_sid: Dict[int, List[Any]] = {}
        for pl in sb_players:
            if not isinstance(pl, dict):
                continue
            aids = pl.get("augmentPlatformIds") or pl.get("augments")
            if not isinstance(aids, list) or not aids:
                continue
            p = _clean_puuid(pl.get("puuid"))
            if p:
                aug_by_puuid[p] = aids
            sid = _safe_int(pl.get("summonerId", 0))
            if sid > 0:
                aug_by_sid[sid] = aids
        if aug_by_puuid or aug_by_sid:
            new_teams = []
            for team in merged["teams"]:
                if not isinstance(team, dict):
                    new_teams.append(team)
                    continue
                t_copy = dict(team)
                new_players = []
                for pl in team.get("players") or []:
                    if not isinstance(pl, dict) or pl.get("augmentPlatformIds"):
                        new_players.append(pl)
                        continue
                    aids = aug_by_puuid.get(_clean_puuid(pl.get("puuid"))) or aug_by_sid.get(
                        _safe_int(pl.get("summonerId", 0))
                    )
                    if aids:
                        pl_copy = dict(pl)
                        pl_copy["augmentPlatformIds"] = aids
                        new_players.append(pl_copy)
                    else:
                        new_players.append(pl)
                t_copy["players"] = new_players
                new_teams.append(t_copy)
            merged["teams"] = new_teams
    return merged


def _has_early_surrender_flag(obj: Any) -> bool:
    if not isinstance(obj, dict):
        return False
    return bool(
        obj.get("gameEndedInEarlySurrender")
        or _safe_int(obj.get("GAME_ENDED_IN_EARLY_SURRENDER", 0)) > 0
        or obj.get("GAME_ENDED_IN_EARLY_SURRENDER") is True
        or obj.get("gameEndedInIGNBSurrender")
        or _safe_int(obj.get("GAME_ENDED_IN_IGNB_SURRENDER", 0)) > 0
        or obj.get("GAME_ENDED_IN_IGNB_SURRENDER") is True
    )


def is_remake(payload: Dict[str, Any]) -> bool:
    payload = unwrap_eog_payload(payload)
    if not payload:
        return False
    if (
        payload.get("invalid") is True
        or payload.get("earlySurrenderAccomplished") is True
        or _has_early_surrender_flag(payload)
    ):
        return True
    eog_res = str(payload.get("endOfGameResult") or "").strip().lower()
    if "abort" in eog_res or "remake" in eog_res:
        return True
    lp = payload.get("localPlayer")
    if isinstance(lp, dict) and (
        _has_early_surrender_flag(lp) or _has_early_surrender_flag(lp.get("stats"))
    ):
        return True
    for team in payload.get("teams") or []:
        if not isinstance(team, dict):
            continue
        for pl in team.get("players") or []:
            if isinstance(pl, dict) and (
                _has_early_surrender_flag(pl)
                or _has_early_surrender_flag(pl.get("stats"))
            ):
                return True
    for p in payload.get("participants") or []:
        if isinstance(p, dict) and (
            _has_early_surrender_flag(p) or _has_early_surrender_flag(p.get("stats"))
        ):
            return True
    return False


# Howling Abyss queues that are not a real 5v5 PvP ARAM (from the client's queue table).
NOT_COUNTED_ARAM_QUEUES = {452: "极地大乱斗 1v1", 860: "极地大乱斗人机", 861: "极地大乱斗人机", 4452: "极地大乱斗人机"}


def classify_game(game: Dict[str, Any]) -> Dict[str, Any]:
    """Same rules as the desktop assistant: only 极地大乱斗 / 海克斯大乱斗 (matchmade, ranked or
    Howling Abyss custom) count; Summoner's Rift (incl. custom 5v5), Arena, URF, bots, ARAM 1v1
    and every other mode never do. Returns {"counted", "hextech", "known"}."""
    game = unwrap_eog_payload(game)
    if not game:
        return {"counted": False, "hextech": False, "known": False}
    mode = str(game.get("gameMode", "") or "").strip().upper()
    queue_id = _safe_int(game.get("queueId", 0))
    map_id = _safe_int(game.get("mapId", 0))
    queue_type = str(game.get("queueType", "") or "").strip().upper()

    def verdict(counted: bool, hextech: bool = False, known: bool = True) -> Dict[str, Any]:
        return {"counted": counted, "hextech": hextech, "known": known}

    if queue_id in NOT_COUNTED_ARAM_QUEUES or "BOT" in queue_type or "1X1" in queue_type:
        return verdict(False)
    if mode:
        if mode == "KIWI" or mode.startswith("KIWI_"):
            return verdict(True, True)
        return verdict(mode == "ARAM")
    if queue_id in HEXTECH_QUEUE_IDS or queue_type.startswith("KIWI") or "MAYHEM" in queue_type:
        return verdict(True, True)
    if queue_id in ARAM_QUEUE_IDS or queue_type.startswith("ARAM"):
        return verdict(True)
    if queue_id > 0:
        return verdict(False)
    if map_id == 12:
        return verdict(True)
    return verdict(False, known=map_id > 0)


def is_aram_or_hextech_game(game: Dict[str, Any]) -> bool:
    return bool(classify_game(game)["counted"])


def normalize_match_detail(
    game: Dict[str, Any],
    local_puuid: Optional[str] = None,
    local_summoner_id: Optional[int] = None,
    include_all_teams: bool = False,
) -> Dict[str, Any]:
    """
    Normalizes an LCU `/lol-match-history/v1/games/{gameId}` payload into
    the hex-aram-ledger `/api/rooms/:code/ingest` schema.
    """
    identities: Dict[int, Dict[str, Any]] = {}
    for entry in game.get("participantIdentities") or []:
        if not isinstance(entry, dict):
            continue
        pid = _safe_int(entry.get("participantId", 0))
        player_info = entry.get("player") or {}
        if pid > 0 and isinstance(player_info, dict):
            identities[pid] = player_info

    raw_participants = list(game.get("participants") or [])
    participants = sorted(
        raw_participants,
        key=lambda p: (
            (0, _safe_int(p.get("participantId", 0)))
            if isinstance(p, dict) and _safe_int(p.get("participantId", 0)) > 0
            else (1, 0)
        ),
    )
    local_team_id: Optional[int] = None

    for p in participants:
        if not isinstance(p, dict):
            continue
        pid = _safe_int(p.get("participantId", 0))
        ident = identities.get(pid, {})
        puuid = str(p.get("puuid") or ident.get("puuid") or "")
        sid = _safe_int(p.get("summonerId") or ident.get("summonerId") or 0)
        if (local_puuid and puuid and puuid == local_puuid) or (
            local_summoner_id and sid and sid == local_summoner_id
        ):
            local_team_id = _safe_int(p.get("teamId", 0)) or None
            break

    is_custom = str(game.get("gameType", "")).upper() == "CUSTOM_GAME"
    keep_both = include_all_teams or is_custom or local_team_id is None

    players: List[Dict[str, Any]] = []
    banned_hits: List[Dict[str, Any]] = []
    local_win: Optional[bool] = None

    for idx, p in enumerate(participants):
        if not isinstance(p, dict) or p.get("botPlayer") or p.get("isBot"):
            continue
        team_id = _safe_int(p.get("teamId", 0))
        if not keep_both and local_team_id is not None and team_id != local_team_id:
            continue

        pid = _safe_int(p.get("participantId", idx + 1))
        ident = identities.get(pid, {})
        stats = p.get("stats") if isinstance(p.get("stats"), dict) else p

        game_name = str(
            p.get("riotIdGameName")
            or ident.get("gameName")
            or p.get("summonerName")
            or ident.get("summonerName")
            or f"玩家{idx + 1}"
        ).strip()
        tag_line = str(p.get("riotIdTagline") or ident.get("tagLine") or "").strip()
        display_name = (
            f"{game_name}#{tag_line}"
            if tag_line and "#" not in game_name
            else game_name
        )

        if local_win is None and isinstance(stats.get("win"), bool):
            if local_team_id is None or team_id == local_team_id:
                local_win = bool(stats.get("win"))

        augments: List[int] = []
        for slot in range(1, 7):
            aid = _safe_int(
                stats.get(f"playerAugment{slot}")
                or p.get(f"playerAugment{slot}")
                or stats.get(f"augment{slot}")
                or 0
            )
            if aid > 0:
                augments.append(aid)

        banned_hits.extend(_detect_banned_augments(display_name, augments))

        players.append(
            {
                "summonerName": display_name,
                "championId": _safe_int(p.get("championId", 0)) or None,
                "championName": p.get("championName"),
                "team10p": "blue" if team_id == 100 else "red" if team_id == 200 else None,
                "damage": _safe_int(stats.get("totalDamageDealtToChampions", 0)),
                "damageTaken": _safe_int(stats.get("totalDamageTaken", 0)),
                "gold": _safe_int(stats.get("goldEarned", 0)),
                "kills": _safe_int(stats.get("kills", 0)),
                "deaths": _safe_int(stats.get("deaths", 0)),
                "assists": _safe_int(stats.get("assists", 0)),
                "healing": _safe_int(stats.get("totalHeal", 0)),
                "pentakills": _safe_int(stats.get("pentaKills", 0)),
                "augments": augments,
            }
        )

    match_outcome = (
        "remake"
        if is_remake(game)
        else "custom"
        if is_custom
        else "loss"
        if local_win is False
        else "win"
    )
    game_mode = str(game.get("gameMode", "")).upper()
    queue_id = _safe_int(game.get("queueId", 0))
    queue_name = (
        "自定义内战"
        if is_custom
        else "海克斯大乱斗"
        if queue_id in HEXTECH_QUEUE_IDS
        or "KIWI" in game_mode
        or any(p["augments"] for p in players)
        else "极地大乱斗"
    )

    return {
        "source": "lcu",
        "gameId": str(game.get("gameId", "")),
        "queueName": queue_name,
        "gameDurationSec": _safe_int(game.get("gameDuration", 0)),
        "matchOutcome": match_outcome,
        "players": players,
        "bannedAugmentsDetected": banned_hits,
    }


def normalize_eog_stats_block(
    eog: Dict[str, Any],
    include_all_teams: bool = False,
    local_puuid: Optional[str] = None,
    local_summoner_id: Optional[int] = None,
) -> Dict[str, Any]:
    """
    Normalizes an LCU `/lol-end-of-game/v1/eog-stats-block` or
    `/lol-end-of-game/v1/gameclient-eog-stats-block` payload.
    Handles UPPER_SNAKE_CASE stats keys used by the live EndOfGame screen.
    """
    eog = unwrap_eog_payload(eog)
    clean_local_puuid = _clean_puuid(local_puuid)
    local_player = eog.get("localPlayer") or {}
    local_team_id = _safe_int(local_player.get("teamId", 0)) or None
    local_win: Optional[bool] = None
    lp_stats = local_player.get("stats") if isinstance(local_player.get("stats"), dict) else {}
    if _safe_int(lp_stats.get("WIN", 0)) > 0 or lp_stats.get("win") is True:
        local_win = True
    elif _safe_int(lp_stats.get("LOSE", 0)) > 0 or lp_stats.get("win") is False:
        local_win = False

    if local_team_id is None:
        for team in eog.get("teams") or []:
            if isinstance(team, dict) and team.get("isPlayerTeam") is True:
                local_team_id = _safe_int(team.get("teamId", 0)) or None
                break
    if local_team_id is None:
        for team in eog.get("teams") or []:
            if not isinstance(team, dict):
                continue
            tid = _safe_int(team.get("teamId", 0)) or None
            for pl in team.get("players") or []:
                if not isinstance(pl, dict):
                    continue
                is_local = (
                    pl.get("isLocalPlayer") is True
                    or pl.get("localPlayer") is True
                    or (clean_local_puuid and _clean_puuid(pl.get("puuid")) == clean_local_puuid)
                    or (local_summoner_id and _safe_int(pl.get("summonerId", 0)) == local_summoner_id)
                )
                if is_local:
                    local_team_id = tid or (_safe_int(pl.get("teamId", 0)) or None)
                    if local_win is None and isinstance(pl.get("stats"), dict):
                        st = pl["stats"]
                        if _safe_int(st.get("WIN", 0)) > 0 or st.get("win") is True:
                            local_win = True
                        elif _safe_int(st.get("LOSE", 0)) > 0 or st.get("win") is False:
                            local_win = False
                    break
            if local_team_id is not None:
                break
    is_custom = (
        str(eog.get("gameType", "")).upper() == "CUSTOM_GAME"
        or str(eog.get("queueType", "")).upper() == "CUSTOM_GAME"
    )
    keep_both = include_all_teams or is_custom or local_team_id is None

    players: List[Dict[str, Any]] = []
    banned_hits: List[Dict[str, Any]] = []

    for team in eog.get("teams") or []:
        if not isinstance(team, dict):
            continue
        team_id = _safe_int(team.get("teamId", 0))
        if not keep_both and local_team_id is not None and team_id != local_team_id:
            continue
        if local_team_id is not None and team_id == local_team_id:
            if isinstance(team.get("isWinningTeam"), bool):
                local_win = bool(team["isWinningTeam"])

        for pl in team.get("players") or []:
            if not isinstance(pl, dict) or pl.get("botPlayer") or pl.get("isBot"):
                continue
            stats = pl.get("stats") if isinstance(pl.get("stats"), dict) else {}
            if local_win is None and (local_team_id is None or team_id == local_team_id):
                if _safe_int(stats.get("WIN", 0)) > 0 or stats.get("win") is True:
                    local_win = True
                elif _safe_int(stats.get("LOSE", 0)) > 0 or stats.get("win") is False:
                    local_win = False
            game_name = str(
                pl.get("riotIdGameName")
                or pl.get("summonerName")
                or f"玩家{len(players) + 1}"
            ).strip()
            tag_line = str(pl.get("riotIdTagLine") or pl.get("riotIdTagline") or "").strip()
            display_name = (
                f"{game_name}#{tag_line}"
                if tag_line and "#" not in game_name
                else game_name
            )

            augments: List[int] = []
            for aug_list in (
                pl.get("augments"),
                pl.get("augmentPlatformIds"),
                stats.get("augmentPlatformIds"),
            ):
                if isinstance(aug_list, list):
                    for raw_aid in aug_list:
                        aid = _safe_int(raw_aid)
                        if aid > 0 and aid not in augments:
                            augments.append(aid)
            for slot in range(1, 7):
                aid = _safe_int(
                    stats.get(f"PLAYER_AUGMENT_{slot}")
                    or stats.get(f"playerAugment{slot}")
                    or pl.get(f"playerAugment{slot}")
                    or 0
                )
                if aid > 0 and aid not in augments:
                    augments.append(aid)

            banned_hits.extend(_detect_banned_augments(display_name, augments))

            players.append(
                {
                    "summonerName": display_name,
                    "championId": _safe_int(pl.get("championId", 0)) or None,
                    "championName": pl.get("championName"),
                    "team10p": "blue" if team_id == 100 else "red" if team_id == 200 else None,
                    "damage": _safe_int(
                        stats.get("TOTAL_DAMAGE_DEALT_TO_CHAMPIONS")
                        or stats.get("totalDamageDealtToChampions")
                        or 0
                    ),
                    "damageTaken": _safe_int(
                        stats.get("TOTAL_DAMAGE_TAKEN")
                        or stats.get("totalDamageTaken")
                        or 0
                    ),
                    "gold": _safe_int(
                        stats.get("GOLD_EARNED") or stats.get("goldEarned") or 0
                    ),
                    "kills": _safe_int(
                        stats.get("CHAMPIONS_KILLED") or stats.get("kills") or 0
                    ),
                    "deaths": _safe_int(
                        stats.get("NUM_DEATHS") or stats.get("deaths") or 0
                    ),
                    "assists": _safe_int(
                        stats.get("ASSISTS") or stats.get("assists") or 0
                    ),
                    "healing": _safe_int(
                        stats.get("TOTAL_HEAL") or stats.get("totalHeal") or 0
                    ),
                    "pentakills": _safe_int(
                        stats.get("PENTA_KILLS") or stats.get("pentaKills") or 0
                    ),
                    "augments": augments,
                }
            )

    match_outcome = (
        "remake"
        if is_remake(eog)
        else "custom"
        if is_custom
        else "loss"
        if local_win is False
        else "win"
    )
    game_mode = str(eog.get("gameMode", "")).upper()
    queue_id = _safe_int(eog.get("queueId", 0))
    queue_name = (
        "自定义内战"
        if is_custom
        else "海克斯大乱斗"
        if queue_id in HEXTECH_QUEUE_IDS
        or "KIWI" in game_mode
        or any(p["augments"] for p in players)
        else "极地大乱斗"
    )

    return {
        "source": "lcu",
        "gameId": str(eog.get("gameId", "")),
        "queueName": queue_name,
        "gameDurationSec": _safe_int(eog.get("gameLength", 0)),
        "matchOutcome": match_outcome,
        "players": players,
        "bannedAugmentsDetected": banned_hits,
    }


def normalize_server_url(raw: str) -> str:
    """
    Normalizes user-supplied server URL / domain / pasted share link into a clean origin:
      - 'aram.example.com' -> 'https://aram.example.com'
      - '127.0.0.1:8787' -> 'http://127.0.0.1:8787'
      - 'https://aram.example.com/?join=AB34CD' -> 'https://aram.example.com'
    """
    text = (raw or "").strip()
    if not text:
        return "http://127.0.0.1:8787"
    if not re.match(r"^https?://", text, flags=re.IGNORECASE):
        lower = text.lower()
        is_local = (
            lower.startswith("localhost")
            or lower.startswith("127.")
            or lower.startswith("192.168.")
            or lower.startswith("10.")
            or re.match(r"^172\.(1[6-9]|2\d|3[01])\.", lower) is not None
        )
        text = f"{'http' if is_local else 'https'}://{text}"
    parsed = urllib.parse.urlsplit(text)
    if not parsed.scheme or not parsed.netloc:
        return text.rstrip("/")
    return f"{parsed.scheme.lower()}://{parsed.netloc}"


def push_match_to_sync_server(
    server_url: str,
    room_code: str,
    payload: Dict[str, Any],
    pin: Optional[str] = None,
    timeout: float = 8.0,
) -> Dict[str, Any]:
    clean_server = normalize_server_url(server_url)
    clean_code = room_code.strip().upper()
    url = f"{clean_server}/api/rooms/{clean_code}/ingest"
    headers = {
        "Content-Type": "application/json; charset=utf-8",
        "Accept": "application/json",
        "User-Agent": "HexAramLedger-LCU-Companion/1.0",
    }
    if pin and pin.strip():
        headers["X-Room-Pin"] = pin.strip()
    data = json.dumps(payload, ensure_ascii=False).encode("utf-8")
    req = urllib.request.Request(url, data=data, method="POST", headers=headers)
    host = (urllib.parse.urlsplit(clean_server).hostname or "").lower()
    direct_opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    if host in ("127.0.0.1", "localhost", "::1"):
        resp_cm = direct_opener.open(req, timeout=timeout)
    else:
        try:
            resp_cm = urllib.request.urlopen(req, timeout=timeout)
        except urllib.error.HTTPError:
            raise
        except (urllib.error.URLError, OSError):
            # Retry once directly without proxy in case a stale Windows system proxy blocked delivery
            resp_cm = direct_opener.open(req, timeout=timeout)
    with resp_cm as resp:
        raw = resp.read().decode("utf-8", errors="replace")
        return json.loads(raw) if raw.strip() else {"ok": True}


def build_demo_match_payload() -> Dict[str, Any]:
    return {
        "source": "lcu",
        "gameId": f"demo_{int(time.time())}",
        "queueName": "海克斯大乱斗 (测试推送)",
        "gameDurationSec": 1125,
        "matchOutcome": "win",
        "players": [
            {
                "summonerName": "炫神",
                "championName": "杰斯",
                "team10p": "blue",
                "damage": 58420,
                "damageTaken": 24100,
                "gold": 16200,
                "kills": 16,
                "deaths": 6,
                "assists": 19,
                "healing": 1800,
                "pentakills": 0,
                "augments": [1001, 1020],
            },
            {
                "summonerName": "龙神",
                "championName": "卡莎",
                "team10p": "blue",
                "damage": 51300,
                "damageTaken": 21500,
                "gold": 15400,
                "kills": 13,
                "deaths": 8,
                "assists": 17,
                "healing": 1200,
                "pentakills": 0,
                "augments": [1008],
            },
            {
                "summonerName": "阿伟",
                "championName": "拉克丝",
                "team10p": "blue",
                "damage": 43210,
                "damageTaken": 19800,
                "gold": 14100,
                "kills": 10,
                "deaths": 7,
                "assists": 24,
                "healing": 5400,
                "pentakills": 0,
                "augments": [1012],
            },
            {
                "summonerName": "老陈",
                "championName": "墨菲特",
                "team10p": "blue",
                "damage": 39800,
                "damageTaken": 48900,
                "gold": 13600,
                "kills": 8,
                "deaths": 11,
                "assists": 22,
                "healing": 2600,
                "pentakills": 0,
                "augments": [1025],
            },
            {
                "summonerName": "小胖",
                "championName": "布隆",
                "team10p": "blue",
                "damage": 19450,
                "damageTaken": 52400,
                "gold": 12400,
                "kills": 3,
                "deaths": 10,
                "assists": 31,
                "healing": 6100,
                "pentakills": 0,
                "augments": [1004],
            },
        ],
        "bannedAugmentsDetected": [
            {
                "summonerName": "老陈",
                "augmentId": 1025,
                "cnName": "俯冲轰炸",
            }
        ],
    }


def is_fatal_lcu_connection_error(exc: Exception) -> bool:
    """
    Distinguishes real LCU disconnects / invalid credentials (which require re-discovery)
    from transient LCU HTTP 404/500/503 responses (e.g. eog-stats-block not ready yet).
    """
    if isinstance(exc, urllib.error.HTTPError):
        return exc.code in (401, 403)
    if isinstance(exc, (urllib.error.URLError, ConnectionError, TimeoutError, OSError)):
        return True
    return False


def probe_lcu_credentials(creds: LcuCredentials) -> bool:
    """Quick liveness check so stale lockfiles/logs fall back cleanly."""
    try:
        client = LcuHttpClient(creds, timeout=1.5)
        res = client.get_json("/lol-gameflow/v1/gameflow-phase")
        return res is not None
    except urllib.error.HTTPError as exc:
        if exc.code in (401, 403):
            return False
        try:
            body = json.loads(exc.read().decode("utf-8", errors="ignore"))
            return isinstance(body, dict) and (
                bool(body.get("errorCode")) or "httpStatus" in body
            )
        except Exception:
            return False
    except Exception:
        return False


def seed_seen_game_ids(client: Any) -> set[str]:
    """
    Reads recent match history IDs on startup so watch mode never falsely pushes
    yesterday's old match when transitioning through WaitingForStats.
    """
    seen: set[str] = set()
    try:
        history = client.get_json(
            "/lol-match-history/v1/products/lol/current-summoner/matches?begIndex=0&endIndex=19"
        )
        games_container = (history or {}).get("games") or {}
        games_list = (
            games_container.get("games")
            if isinstance(games_container, dict)
            else games_container
        ) or []
        for summary in games_list:
            if isinstance(summary, dict) and summary.get("gameId"):
                seen.add(str(summary["gameId"]))
    except Exception:
        pass
    return seen


def fetch_latest_lcu_match(
    client: Any,
    all_modes: bool = False,
    include_all_teams: bool = False,
    exclude_game_ids: Optional[Iterable[str]] = None,
    expected_game_id: Optional[str] = None,
) -> Optional[Dict[str, Any]]:
    excluded = {str(g) for g in (exclude_game_ids or ())}
    expected = str(expected_game_id) if expected_game_id else None

    summoner = client.get_json("/lol-summoner/v1/current-summoner") or {}
    local_puuid = _clean_puuid(summoner.get("puuid")) or None
    local_sid = _safe_int(summoner.get("summonerId", 0)) or None

    # 1) Try live EOG endpoints first (eog-stats-block & gameclient-eog-stats-block)
    for eog_endpoint in (
        "/lol-end-of-game/v1/eog-stats-block",
        "/lol-end-of-game/v1/gameclient-eog-stats-block",
    ):
        try:
            raw_eog = client.get_json(eog_endpoint)
            eog = unwrap_eog_payload(raw_eog) if isinstance(raw_eog, dict) else {}
            if eog and eog.get("gameId") and eog.get("teams"):
                eog_gid = str(eog["gameId"])
                if (
                    eog_gid not in excluded
                    and (expected is None or eog_gid == expected)
                    and (all_modes or is_aram_or_hextech_game(eog))
                ):
                    return normalize_eog_stats_block(
                        eog,
                        include_all_teams=include_all_teams,
                        local_puuid=local_puuid,
                        local_summoner_id=local_sid,
                    )
        except Exception:
            pass

    # 2) Direct GET /lol-match-history/v1/games/{expected_game_id} before matches list fallback
    if expected and expected not in excluded:
        try:
            detail = client.get_json(f"/lol-match-history/v1/games/{expected}")
            if isinstance(detail, dict) and detail.get("participants"):
                if all_modes or is_aram_or_hextech_game(detail):
                    return normalize_match_detail(
                        detail,
                        local_puuid=local_puuid,
                        local_summoner_id=local_sid,
                        include_all_teams=include_all_teams,
                    )
        except Exception:
            pass

    # 3) Fallback to recent match history
    history = client.get_json(
        "/lol-match-history/v1/products/lol/current-summoner/matches?begIndex=0&endIndex=19"
    )
    games_container = (history or {}).get("games") or {}
    games_list = (
        games_container.get("games")
        if isinstance(games_container, dict)
        else games_container
    ) or []

    for summary in games_list:
        if not isinstance(summary, dict):
            continue
        if not all_modes and not is_aram_or_hextech_game(summary):
            continue
        game_id = summary.get("gameId")
        if not game_id:
            continue
        gid_str = str(game_id)
        if gid_str in excluded:
            continue
        if expected is not None and gid_str != expected:
            continue
        detail = client.get_json(f"/lol-match-history/v1/games/{game_id}")
        if isinstance(detail, dict) and detail.get("participants"):
            return normalize_match_detail(
                detail,
                local_puuid=local_puuid,
                local_summoner_id=local_sid,
                include_all_teams=include_all_teams,
            )
    return None


def deliver_payload(args: argparse.Namespace, payload: Dict[str, Any]) -> bool:
    if args.dump_json:
        out_path = Path(args.dump_json)
        out_path.write_text(
            json.dumps(payload, ensure_ascii=False, indent=2), encoding="utf-8"
        )
        print(f"[OK] 已将战绩 JSON 导出到：{out_path}")

    if args.room:
        try:
            res = push_match_to_sync_server(
                server_url=args.server,
                room_code=args.room,
                payload=payload,
                pin=args.pin,
            )
            dup = res.get("duplicate", False)
            print(
                f"[OK] {'战绩已存在（去重跳过）' if dup else '战绩已实时推送到房间'} "
                f"{args.room.upper()} | gameId={payload.get('gameId')} | "
                f"玩家数={len(payload.get('players', []))} | "
                f"禁炸检出={len(payload.get('bannedAugmentsDetected', []))}"
            )
            return True
        except urllib.error.HTTPError as exc:
            err_body = exc.read().decode("utf-8", errors="replace")
            print(f"[ERR] 推送失败 HTTP {exc.code}: {err_body}")
            return False
        except Exception as exc:
            print(f"[ERR] 无法连接到同步服务器 {args.server}: {exc}")
            return False
    return True


def build_arg_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        description="海克斯大乱斗 · Windows 本机 LCU 战绩自动推送伴侣工具"
    )
    parser.add_argument(
        "--server",
        default=os.environ.get("HEX_ARAM_SERVER", "http://127.0.0.1:8787"),
        help="云端域名或同步服务地址（例如 https://hd.thewzy.com，也可通过环境变量 HEX_ARAM_SERVER 指定）",
    )
    parser.add_argument(
        "--room",
        default="",
        help="多人联机房间码（例如 ABCDEF）",
    )
    parser.add_argument(
        "--pin",
        default="",
        help="房间编辑口令 PIN（如房主设置了口令）",
    )
    parser.add_argument(
        "--lockfile",
        default="",
        help="手动指定 LoL lockfile 路径（可选；留空自动双通道发现）",
    )
    parser.add_argument(
        "--interval",
        type=float,
        default=3.0,
        help="轮询游戏结算状态间隔秒数（默认 3.0）",
    )
    parser.add_argument(
        "--all-modes",
        action="store_true",
        help="不过滤游戏模式（默认仅推送大乱斗/海克斯大乱斗）",
    )
    parser.add_argument(
        "--include-all-teams",
        action="store_true",
        help="包含双方 10 名玩家（适用于 10 人自定义内战）",
    )
    parser.add_argument(
        "--push-latest",
        action="store_true",
        help="立即拉取并推送最近 1 局战绩后退出",
    )
    parser.add_argument(
        "--demo-push",
        action="store_true",
        help="发送 1 局模拟海克斯大乱斗战绩测试推送链路（无需启动游戏）",
    )
    parser.add_argument(
        "--dump-json",
        default="",
        help="将拉取到的战绩另存为本地 JSON 文件（支持离线导入网页）",
    )
    return parser


def main(argv: Optional[Sequence[str]] = None) -> int:
    args = build_arg_parser().parse_args(argv)

    if not args.room and not args.dump_json:
        print("[提示] 请指定 --room <房间码> 或 --dump-json <输出文件>。")
        print("示例: python companion/lcu_bridge.py --server https://hd.thewzy.com --room ABCDEF")
        return 2

    if args.demo_push:
        payload = build_demo_match_payload()
        return 0 if deliver_payload(args, payload) else 1

    args.server = normalize_server_url(args.server)
    print("============================================================")
    print("  海克斯大乱斗 · LCU 战绩自动推送伴侣")
    print(f"  目标同步服务: {args.server}  |  房间码: {args.room.upper() or '(仅本地导出)'}")
    print("  支持三通道发现：lockfile -> 进程命令行 -> *_LeagueClientUx.log")
    print("============================================================")

    pushed_game_ids: set[str] = set()
    seeded_baseline = False
    active_game_id: Optional[str] = None
    last_phase: Optional[str] = None
    cached_creds: Optional[LcuCredentials] = None

    while True:
        if cached_creds is None:
            creds, diags = discover_lcu_credentials(
                explicit_lockfile=args.lockfile or None,
                probe_fn=probe_lcu_credentials,
                active_pids=query_windows_league_pids(),
            )
            if creds is None:
                if args.push_latest:
                    print("[ERR] 未检测到运行中的英雄联盟客户端 (LeagueClientUx.exe)。")
                    print(f"      诊断信息: {', '.join(diags)}")
                    print("      若以管理员权限启动了 WeGame，请尝试以相同权限运行本工具。")
                    return 1
                print("[等待] 未检测到运行中的英雄联盟客户端，将在 5 秒后重试...")
                time.sleep(5.0)
                continue
            cached_creds = creds
            print(
                f"[已连接 LCU] 通道={creds.source} | 端口={creds.port} | PID={creds.pid or '-'}"
            )

        client = LcuHttpClient(cached_creds)

        if args.push_latest:
            try:
                match = fetch_latest_lcu_match(
                    client,
                    all_modes=args.all_modes,
                    include_all_teams=args.include_all_teams,
                )
                if not match:
                    print("[提示] 最近 5 局历史中未找到符合条件的大乱斗对局（可加 --all-modes 放宽过滤）。")
                    return 1
                if match.get("matchOutcome") == "remake":
                    print(f"[重开跳过] 最近一局 gameId={match.get('gameId')} 为提前重开作废局，不推送至云端房间。")
                    if args.dump_json:
                        out_path = Path(args.dump_json)
                        out_path.write_text(
                            json.dumps(match, ensure_ascii=False, indent=2), encoding="utf-8"
                        )
                        print(f"[OK] 已将重开战绩 JSON 导出到：{out_path}")
                    return 0
                return 0 if deliver_payload(args, match) else 1
            except Exception as exc:
                print(f"[ERR] 读取 LCU 战绩失败: {exc}")
                return 1

        if not seeded_baseline:
            baseline = seed_seen_game_ids(client)
            pushed_game_ids.update(baseline)
            seeded_baseline = True
            if baseline:
                print(
                    f"[初始化] 已跳过启动前最近 {len(baseline)} 局历史对局，等待新对局结束自动推数..."
                )

        try:
            phase = client.get_json("/lol-gameflow/v1/gameflow-phase")
            phase_str = str(phase)
            if phase_str != last_phase:
                print(f"[状态变更] 当前客户端阶段: {phase_str}")
                last_phase = phase_str

            if phase_str in ("GameStart", "InProgress", "Reconnect"):
                try:
                    sess = client.get_json("/lol-gameflow/v1/session") or {}
                    gid = (sess.get("gameData") or {}).get("gameId")
                    if gid and str(gid) != "0":
                        active_game_id = str(gid)
                except Exception:
                    pass
            elif phase_str in ("EndOfGame", "PreEndOfGame", "WaitingForStats"):
                if not active_game_id or active_game_id in pushed_game_ids:
                    try:
                        sess = client.get_json("/lol-gameflow/v1/session") or {}
                        gid = (sess.get("gameData") or {}).get("gameId")
                        if gid and str(gid) != "0":
                            active_game_id = str(gid)
                    except Exception:
                        pass
                fresh_expected = (
                    active_game_id
                    if (active_game_id and active_game_id not in pushed_game_ids)
                    else None
                )
                try:
                    match = fetch_latest_lcu_match(
                        client,
                        all_modes=args.all_modes,
                        include_all_teams=args.include_all_teams,
                        exclude_game_ids=pushed_game_ids,
                        expected_game_id=fresh_expected,
                    )
                    if match and match.get("gameId") and match["gameId"] not in pushed_game_ids:
                        if match.get("matchOutcome") == "remake":
                            print(f"[重开跳过] gameId={match['gameId']} 判定提前重开，已自动作废跳过推送。")
                            pushed_game_ids.add(str(match["gameId"]))
                        elif deliver_payload(args, match):
                            pushed_game_ids.add(str(match["gameId"]))
                except Exception as fetch_exc:
                    if is_fatal_lcu_connection_error(fetch_exc):
                        raise
                    # Transient 404/503 while game stats finalize: keep waiting cleanly
        except Exception as exc:
            if is_fatal_lcu_connection_error(exc):
                print("[提示] 与 LCU 客户端断开连接，准备重新探测...")
                cached_creds = None
                last_phase = None
                seeded_baseline = False
                active_game_id = None
            else:
                print(f"[警告] 轮询 LCU 临时异常（将自动重试）: {exc}")

        time.sleep(max(1.0, args.interval))


if __name__ == "__main__":
    try:
        sys.exit(main())
    except KeyboardInterrupt:
        print("\n已停止 LCU 战绩监听。")
        sys.exit(0)

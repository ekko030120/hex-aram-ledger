#!/usr/bin/env python3
"""
Launch BOTH:
  1. The compiled HexAramAssistant.exe in headless demo mode, and
  2. The local Hex ARAM Ranch Ledger web app (`dist/` via `server/index.mjs`),
and capture crisp 2x Retina (2160x1400) screenshots via headless Microsoft Edge
for the GitHub README (`docs/screenshots/`) and Bilibili 1080p promo (`promo/shots/`).
"""

from __future__ import annotations

import base64
import hashlib
import json
import os
import shutil
import socket
import struct
import subprocess
import tempfile
import time
import urllib.parse
import urllib.request
from pathlib import Path

PROJECT_ROOT = Path(__file__).resolve().parent.parent
EXE_PATH = PROJECT_ROOT / "downloads" / "HexAramAssistant.exe"
SERVER_ENTRY = PROJECT_ROOT / "server" / "index.mjs"
DIST_INDEX = PROJECT_ROOT / "dist" / "index.html"
SHOTS_DIR = PROJECT_ROOT / "promo" / "shots"
DOCS_SHOTS_DIR = PROJECT_ROOT / "docs" / "screenshots"


def find_edge() -> Path:
    candidates = [
        Path(os.environ.get("ProgramFiles(x86)", "")) / "Microsoft/Edge/Application/msedge.exe",
        Path(os.environ.get("ProgramFiles", "")) / "Microsoft/Edge/Application/msedge.exe",
        Path(os.environ.get("ProgramFiles", "")) / "Google/Chrome/Application/chrome.exe",
    ]
    for p in candidates:
        if p.is_file():
            return p
    raise FileNotFoundError("msedge.exe not found")


def find_free_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
        s.bind(("127.0.0.1", 0))
        return int(s.getsockname()[1])


def wait_http_ok(url: str, timeout: float = 12.0) -> None:
    deadline = time.time() + timeout
    while time.time() < deadline:
        try:
            with urllib.request.urlopen(url, timeout=1.0) as resp:
                if resp.status == 200:
                    return
        except Exception:
            time.sleep(0.15)
    raise RuntimeError(f"Service did not become ready at {url}")


def post_json(port: int, path: str, payload: dict) -> dict:
    data = json.dumps(payload).encode("utf-8")
    req = urllib.request.Request(
        f"http://127.0.0.1:{port}{path}",
        data=data,
        headers={"Content-Type": "application/json"},
        method="POST",
    )
    with urllib.request.urlopen(req, timeout=5.0) as resp:
        return json.loads(resp.read().decode("utf-8"))


def capture_shot(
    edge: Path,
    profile_dir: Path,
    url: str,
    out_path: Path,
    width: int = 1080,
    height: int = 700,
    scale: int = 2,
) -> None:
    cmd = [
        str(edge),
        "--headless=new",
        "--disable-gpu",
        "--hide-scrollbars",
        f"--user-data-dir={profile_dir}",
        f"--force-device-scale-factor={scale}",
        f"--window-size={width},{height}",
        "--virtual-time-budget=2500",
        f"--screenshot={out_path}",
        url,
    ]
    subprocess.run(cmd, check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


class MinimalCDP:
    """Zero-dependency RFC 6455 WebSocket client for headless Edge CDP."""

    def __init__(self, ws_url: str, timeout: float = 15.0) -> None:
        parsed = urllib.parse.urlparse(ws_url)
        host = parsed.hostname or "127.0.0.1"
        port = parsed.port or 80
        path = parsed.path or "/"
        if parsed.query:
            path += "?" + parsed.query

        self.sock = socket.create_connection((host, port), timeout=timeout)
        self.sock.settimeout(timeout)
        self._buf = bytearray()
        self._next_id = 1

        key = base64.b64encode(os.urandom(16)).decode("ascii")
        req = (
            f"GET {path} HTTP/1.1\r\n"
            f"Host: {host}:{port}\r\n"
            f"Upgrade: websocket\r\n"
            f"Connection: Upgrade\r\n"
            f"Sec-WebSocket-Key: {key}\r\n"
            f"Sec-WebSocket-Version: 13\r\n\r\n"
        ).encode("ascii")
        self.sock.sendall(req)

        # Read HTTP upgrade header
        while b"\r\n\r\n" not in self._buf:
            chunk = self.sock.recv(4096)
            if not chunk:
                raise RuntimeError("CDP WebSocket handshake closed unexpectedly")
            self._buf.extend(chunk)
        sep = self._buf.index(b"\r\n\r\n")
        header = bytes(self._buf[:sep]).decode("latin-1")
        del self._buf[: sep + 4]
        if "101 " not in header.splitlines()[0]:
            raise RuntimeError(f"CDP WebSocket upgrade failed: {header.splitlines()[0]}")

        expected = base64.b64encode(
            hashlib.sha1((key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11").encode("ascii")).digest()
        ).decode("ascii")
        if expected not in header:
            raise RuntimeError("CDP WebSocket accept mismatch")

    def close(self) -> None:
        try:
            self.sock.close()
        except Exception:
            pass

    def _read_exact(self, n: int) -> bytes:
        while len(self._buf) < n:
            chunk = self.sock.recv(max(4096, n - len(self._buf)))
            if not chunk:
                raise RuntimeError("CDP WebSocket closed while reading frame")
            self._buf.extend(chunk)
        out = bytes(self._buf[:n])
        del self._buf[:n]
        return out

    def _send_frame(self, opcode: int, payload: bytes) -> None:
        mask = os.urandom(4)
        header = bytearray([0x80 | opcode])
        ln = len(payload)
        if ln < 126:
            header.append(0x80 | ln)
        elif ln < 65536:
            header.append(0x80 | 126)
            header.extend(struct.pack("!H", ln))
        else:
            header.append(0x80 | 127)
            header.extend(struct.pack("!Q", ln))
        header.extend(mask)
        masked = bytes(b ^ mask[i & 3] for i, b in enumerate(payload))
        self.sock.sendall(bytes(header) + masked)

    def _recv_message(self) -> str:
        chunks: list[bytes] = []
        while True:
            b0, b1 = self._read_exact(2)
            fin = bool(b0 & 0x80)
            opcode = b0 & 0x0F
            masked = bool(b1 & 0x80)
            ln = b1 & 0x7F
            if ln == 126:
                ln = struct.unpack("!H", self._read_exact(2))[0]
            elif ln == 127:
                ln = struct.unpack("!Q", self._read_exact(8))[0]
            mask = self._read_exact(4) if masked else None
            payload = self._read_exact(ln)
            if mask:
                payload = bytes(b ^ mask[i & 3] for i, b in enumerate(payload))
            if opcode == 0x8:
                raise RuntimeError("CDP WebSocket closed by browser")
            if opcode == 0x9:
                self._send_frame(0xA, payload)
                continue
            if opcode == 0xA:
                continue
            chunks.append(payload)
            if fin:
                return b"".join(chunks).decode("utf-8")

    def call(self, method: str, params: dict | None = None) -> dict:
        cid = self._next_id
        self._next_id += 1
        msg = json.dumps({"id": cid, "method": method, "params": params or {}}).encode("utf-8")
        self._send_frame(0x1, msg)
        while True:
            raw = self._recv_message()
            data = json.loads(raw)
            if data.get("id") == cid:
                if "error" in data:
                    raise RuntimeError(f"CDP {method} failed: {data['error']}")
                return data.get("result", {})

    def eval_js(self, expr: str):
        res = self.call(
            "Runtime.evaluate",
            {"expression": expr, "awaitPromise": True, "returnByValue": True},
        )
        if "exceptionDetails" in res:
            raise RuntimeError(f"JS eval error: {res['exceptionDetails']}")
        return res.get("result", {}).get("value")

    def screenshot(self, out_path: Path) -> None:
        res = self.call("Page.captureScreenshot", {"format": "png", "fromSurface": True})
        out_path.write_bytes(base64.b64decode(res["data"]))


def capture_web_ranch_shots(edge: Path, profile_dir: Path) -> None:
    """Launch the built Web Ranch Ledger locally and capture crisp 2x Retina shots via CDP."""
    if not DIST_INDEX.is_file():
        raise FileNotFoundError(f"Missing web build output: {DIST_INDEX} (run `npm run build` first)")

    web_port = find_free_port()
    cdp_port = find_free_port()

    env = os.environ.copy()
    env["HOST"] = "127.0.0.1"
    env["PORT"] = str(web_port)
    env["SYNC_DATA_DIR"] = "memory"

    srv_proc = subprocess.Popen(
        ["node", str(SERVER_ENTRY)],
        cwd=str(PROJECT_ROOT),
        env=env,
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
    )
    edge_proc = None
    cdp = None
    try:
        wait_http_ok(f"http://127.0.0.1:{web_port}/api/health")

        edge_proc = subprocess.Popen(
            [
                str(edge),
                "--headless=new",
                "--disable-gpu",
                "--hide-scrollbars",
                "--no-first-run",
                "--no-default-browser-check",
                f"--user-data-dir={profile_dir}",
                f"--remote-debugging-port={cdp_port}",
                "--window-size=1080,700",
                f"http://127.0.0.1:{web_port}/",
            ],
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )

        # Wait for CDP target listing
        deadline = time.time() + 12.0
        ws_url = None
        while time.time() < deadline:
            try:
                with urllib.request.urlopen(f"http://127.0.0.1:{cdp_port}/json", timeout=1.0) as resp:
                    targets = json.loads(resp.read().decode("utf-8"))
                for t in targets:
                    if t.get("type") == "page" and t.get("webSocketDebuggerUrl"):
                        ws_url = t["webSocketDebuggerUrl"]
                        break
                if ws_url:
                    break
            except Exception:
                time.sleep(0.15)
        if not ws_url:
            raise RuntimeError("Could not acquire headless Edge CDP target")

        cdp = MinimalCDP(ws_url)
        cdp.call("Page.enable")
        cdp.call("Runtime.enable")
        cdp.call(
            "Emulation.setDeviceMetricsOverride",
            {"width": 1080, "height": 700, "deviceScaleFactor": 2, "mobile": False},
        )

        # Wait until main navigation mounts with demo room loaded
        for _ in range(40):
            ready = cdp.eval_js(
                "Boolean(document.querySelector('nav[aria-label=\"主导航\"]'))"
            )
            if ready:
                break
            time.sleep(0.15)
        time.sleep(0.5)

        def click_button_text(label_prefix: str) -> bool:
            js = f"""
            (() => {{
              const btns = Array.from(document.querySelectorAll('button'));
              const hit = btns.find(b => (b.innerText || '').trim().startsWith({json.dumps(label_prefix)}));
              if (!hit) return false;
              hit.click();
              return true;
            }})()
            """
            ok = bool(cdp.eval_js(js))
            time.sleep(0.55)
            return ok

        # Shot 11: Web Ranch Settlement (Bitmask DP Minimal Transfers + 鸡/羊/牛 + 全员排行 + 把挂大比分)
        assert click_button_text("结算"), "Failed to click 结算 tab"
        # Use a clean 1.543 aspect ratio (matching 1080x700) sized to frame Optimal Transfers +
        # all 6 players + 把挂大比分 + bottom backup footer completely with zero clipped bars
        cdp.call(
            "Emulation.setDeviceMetricsOverride",
            {"width": 1320, "height": 856, "deviceScaleFactor": 2, "mobile": False},
        )
        cdp.eval_js("document.documentElement.style.zoom = '0.70'; window.scrollTo(0, 0);")
        time.sleep(0.45)
        cdp.screenshot(SHOTS_DIR / "11_web_ranch_settlement.png")

        # Shot 12: Web Round History (expand Round 1: 4抓1 + 伤害牛牛 21111 神龙炸弹 + 把挂)
        assert click_button_text("对局流水"), "Failed to click 对局流水 sub-tab"
        cdp.call(
            "Emulation.setDeviceMetricsOverride",
            {"width": 1160, "height": 752, "deviceScaleFactor": 2, "mobile": False},
        )
        cdp.eval_js(
            """
            (() => {
              document.documentElement.style.zoom = '0.92';
              const articles = Array.from(document.querySelectorAll('article'));
              for (const art of articles) {
                const isR1 = (art.innerText || '').includes('第 1 局');
                const toggleBtn = art.querySelector('button[aria-label*="本局明细"]');
                if (!toggleBtn) continue;
                const isExpanded = (toggleBtn.getAttribute('aria-label') || '').includes('收起');
                if (isR1 && !isExpanded) toggleBtn.click();
                if (!isR1 && isExpanded) toggleBtn.click();
              }
              setTimeout(() => {
                const r3 = Array.from(document.querySelectorAll('article')).find(a => (a.innerText || '').includes('第 3 局'));
                const header = document.querySelector('header');
                const hh = header ? header.getBoundingClientRect().height : 96;
                if (r3) {
                  const top = r3.getBoundingClientRect().top + window.scrollY - hh + 8;
                  window.scrollTo(0, Math.max(0, top));
                }
              }, 120);
            })()
            """
        )
        time.sleep(0.65)
        cdp.screenshot(SHOTS_DIR / "13_web_ranch_history.png")

        # Shot 13 (12_web_niuniu_dragon): 5-digit Damage NiuNiu Sandbox (C(n,5) + 21111 神龙炸弹)
        # Frame all 5 NiuNiu players + BOTH intact bottom cards (all 5 ZJH players + Red Packet Simulator)
        cdp.call(
            "Emulation.setDeviceMetricsOverride",
            {"width": 1320, "height": 856, "deviceScaleFactor": 2, "mobile": False},
        )
        cdp.eval_js("document.documentElement.style.zoom = '0.72'; window.scrollTo(0, 0);")
        assert click_button_text("设置"), "Failed to click 设置 tab"
        assert click_button_text("算牌工具"), "Failed to click 算牌工具 sub-tab"
        # Wait for lazy-loaded ToolkitTab to render
        for _ in range(30):
            loaded = cdp.eval_js("document.body.innerText.includes('21111')")
            if loaded:
                break
            time.sleep(0.15)
        cdp.eval_js("document.documentElement.style.zoom = '0.71'; window.scrollTo(0, 0);")
        time.sleep(0.5)
        cdp.screenshot(SHOTS_DIR / "12_web_niuniu_dragon.png")

        print("[OK] Captured 3 crisp 2x Retina Web Ranch Ledger screenshots via Edge CDP")
    finally:
        if cdp:
            cdp.close()
        if edge_proc:
            edge_proc.terminate()
            try:
                edge_proc.wait(timeout=3)
            except Exception:
                edge_proc.kill()
        srv_proc.terminate()
        try:
            srv_proc.wait(timeout=3)
        except Exception:
            srv_proc.kill()


def capture_scrolled_drawer_shot(edge: Path, profile_dir: Path, url: str, out_path: Path) -> None:
    """Capture the Management Drawer scrolled cleanly to show Banned Augments, Cloud Sync & WeGame Diagnostics."""
    cdp_port = find_free_port()
    edge_proc = subprocess.Popen(
        [
            str(edge),
            "--headless=new",
            "--disable-gpu",
            "--hide-scrollbars",
            "--no-first-run",
            "--no-default-browser-check",
            f"--user-data-dir={profile_dir}",
            f"--remote-debugging-port={cdp_port}",
            "--window-size=1080,700",
            url,
        ],
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
    )
    cdp = None
    try:
        deadline = time.time() + 12.0
        ws_url = None
        while time.time() < deadline:
            try:
                with urllib.request.urlopen(f"http://127.0.0.1:{cdp_port}/json", timeout=1.0) as resp:
                    targets = json.loads(resp.read().decode("utf-8"))
                for t in targets:
                    if t.get("type") == "page" and t.get("webSocketDebuggerUrl"):
                        ws_url = t["webSocketDebuggerUrl"]
                        break
                if ws_url:
                    break
            except Exception:
                time.sleep(0.15)
        if not ws_url:
            raise RuntimeError("Could not acquire headless Edge CDP target for drawer shot")

        cdp = MinimalCDP(ws_url)
        cdp.call("Page.enable")
        cdp.call("Runtime.enable")
        cdp.call(
            "Emulation.setDeviceMetricsOverride",
            {"width": 1080, "height": 700, "deviceScaleFactor": 2, "mobile": False},
        )
        for _ in range(40):
            ready = cdp.eval_js("Boolean(document.querySelector('#sideDrawer .side-body .side-sec'))")
            if ready:
                break
            time.sleep(0.15)
        time.sleep(0.45)
        # Scroll drawer cleanly to section 4 (三禁海克斯自动检出 + 云端多设备同步 + WeGame 连接诊断)
        cdp.eval_js(
            """
            (() => {
              const body = document.querySelector('#sideDrawer .side-body');
              const secs = body ? Array.from(body.querySelectorAll('.side-sec')) : [];
              if (body && secs.length >= 4) {
                const target = secs[3];
                const bodyTop = body.getBoundingClientRect().top;
                const secTop = target.getBoundingClientRect().top;
                body.scrollTop = Math.max(0, body.scrollTop + (secTop - bodyTop) - 10);
              }
            })()
            """
        )
        time.sleep(0.35)
        cdp.screenshot(out_path)
    finally:
        if cdp:
            cdp.close()
        edge_proc.terminate()
        try:
            edge_proc.wait(timeout=3)
        except Exception:
            edge_proc.kill()


def main() -> None:
    if not EXE_PATH.is_file():
        raise FileNotFoundError(f"Missing compiled binary: {EXE_PATH}")

    edge = find_edge()
    SHOTS_DIR.mkdir(parents=True, exist_ok=True)
    DOCS_SHOTS_DIR.mkdir(parents=True, exist_ok=True)

    port = find_free_port()
    with tempfile.TemporaryDirectory(prefix="hex_assistant_appdata_") as appdata_dir:
        exe_env = os.environ.copy()
        exe_env["LOCALAPPDATA"] = appdata_dir
        proc = subprocess.Popen(
            [str(EXE_PATH), "--headless", "--demo", "--port", str(port)],
            env=exe_env,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )
        try:
            wait_http_ok(f"http://127.0.0.1:{port}/api/ping")
            base = f"http://127.0.0.1:{port}"

            with tempfile.TemporaryDirectory(prefix="hex_edge_shot_") as prof:
                pdir = Path(prof)

                # 1. Tab 0: 2+2+1 Dark Warm Charcoal
                post_json(port, "/api/damage/demo", {"preset": "5p", "openVote": False})
                capture_shot(edge, pdir, f"{base}/?theme=dark&tab=0&backdrop=0", SHOTS_DIR / "01_match_dark_221.png")

                # 2. Tab 0: Non-blocking Bottom Factor Vote Drawer (>2/3 live vote)
                post_json(port, "/api/damage/demo", {"preset": "5p", "openVote": True})
                capture_shot(edge, pdir, f"{base}/?theme=dark&tab=0&backdrop=0", SHOTS_DIR / "02_vote_drawer_dark.png")

                # 3. Tab 1: Settlement Hero Winner Banner + Same-Scale Dual-Layer Damage Bars
                post_json(port, "/api/damage/demo", {"preset": "5p", "openVote": False})
                capture_shot(edge, pdir, f"{base}/?theme=dark&tab=1&backdrop=0", SHOTS_DIR / "03_settlement_dark.png")

                # 4. Tab 2: Tonight Leaderboard (3 KPIs + Ranked Table + History)
                capture_shot(edge, pdir, f"{base}/?theme=dark&tab=2&backdrop=0", SHOTS_DIR / "04_leaderboard_dark.png")

                # 5. Tab 0: Warm Parchment Light Theme
                capture_shot(edge, pdir, f"{base}/?theme=light&tab=0&backdrop=0", SHOTS_DIR / "05_match_light.png")

                # 6. Tab 1: Light Theme Settlement
                capture_shot(edge, pdir, f"{base}/?theme=light&tab=1&backdrop=0", SHOTS_DIR / "06_settlement_light.png")

                # 7. Tab 0: 10-Player Custom 5v5 Mode
                post_json(port, "/api/damage/demo", {"preset": "10p", "openVote": False})
                capture_shot(edge, pdir, f"{base}/?theme=dark&tab=0&backdrop=0", SHOTS_DIR / "07_custom10_dark.png")

                # 8. Management Slide-Over Drawer (scrolled cleanly to Banned Augments + Cloud Sync + WeGame Diagnostics)
                post_json(port, "/api/damage/demo", {"preset": "5p", "openVote": False})
                with tempfile.TemporaryDirectory(prefix="hex_drawer_cdp_") as drawer_prof:
                    capture_scrolled_drawer_shot(
                        edge,
                        Path(drawer_prof),
                        f"{base}/?theme=dark&tab=0&backdrop=0&drawer=1",
                        SHOTS_DIR / "08_manage_drawer.png",
                    )

                # 9. Compact In-Game Floating HUD view (/hud)
                capture_shot(edge, pdir, f"{base}/hud", SHOTS_DIR / "09_hud_overlay.png", width=560, height=265, scale=2)

                # 10. Remake Void State
                post_json(port, "/api/damage/demo", {"preset": "remake", "openVote": False})
                capture_shot(edge, pdir, f"{base}/?theme=dark&tab=1&backdrop=0", SHOTS_DIR / "10_remake_void.png")
        finally:
            try:
                post_json(port, "/api/quit", {})
                proc.wait(timeout=3)
            except Exception:
                proc.terminate()

    # Capture Web Ranch Ledger screenshots (Bitmask DP + 鸡/羊/牛 + 把挂 + 伤害算牛牛 21111 神龙炸弹)
    with tempfile.TemporaryDirectory(prefix="hex_web_cdp_") as web_prof:
        capture_web_ranch_shots(edge, Path(web_prof))

    # Copy flagship desktop + web screenshots to docs/screenshots/ for GitHub README
    for src_name, dst_name in [
        ("01_match_dark_221.png", "tab1-match-dark.png"),
        ("02_vote_drawer_dark.png", "tab1-vote-drawer.png"),
        ("03_settlement_dark.png", "tab2-settlement-bars.png"),
        ("04_leaderboard_dark.png", "tab3-leaderboard.png"),
        ("05_match_light.png", "tab1-match-light.png"),
        ("11_web_ranch_settlement.png", "web-ranch-settlement.png"),
        ("12_web_niuniu_dragon.png", "web-niuniu-dragon.png"),
    ]:
        shutil.copy2(SHOTS_DIR / src_name, DOCS_SHOTS_DIR / dst_name)

    print(f"[OK] Captured 13 crisp 2x Retina screenshots into {SHOTS_DIR} and synced 7 into {DOCS_SHOTS_DIR}")


if __name__ == "__main__":
    main()

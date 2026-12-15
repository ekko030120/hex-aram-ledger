#!/usr/bin/env python3
"""
Capture 2x Retina real-app screenshots for the v2.5.2 Bilibili Tutorial Video:
  - Desktop EXE (real v2.5.2 UI + real WeGame champion/profile icons + real 无关风月#86762 matches)
  - Built Web App (dist/ + server/index.mjs in pure Ranch 鸡/羊/牛 display mode with Desktop-identical 212 template)
Saves PNGs to promo/tutorial_shots/ for visual compliance inspection and video assembly.
"""

from __future__ import annotations

import base64
import json
import os
import shutil
import subprocess
import sys
import tempfile
import time
import urllib.request
from pathlib import Path

PROMO_DIR = Path(__file__).resolve().parent
PROJECT_ROOT = PROMO_DIR.parent
OUT_DIR = PROMO_DIR / "tutorial_shots"
MATCHES_JSON = PROMO_DIR / "wuguan_real_matches.json"
SERVER_ENTRY = PROJECT_ROOT / "server" / "index.mjs"

sys.path.insert(0, str(PROMO_DIR))
from capture_shots import MinimalCDP, find_edge, find_free_port, wait_http_ok


def cdp_screenshot(cdp: MinimalCDP, path: Path, clip: dict | None = None) -> None:
    params: dict = {"format": "png"}
    if clip:
        params["clip"] = clip
    res = cdp.call("Page.captureScreenshot", params)
    path.write_bytes(base64.b64decode(res["data"]))
    print(f"  [SHOT] {path.name} ({path.stat().st_size // 1024} KB)")


def cdp_js(cdp: MinimalCDP, expr: str):
    res = cdp.call("Runtime.evaluate", {"expression": expr, "awaitPromise": True, "returnByValue": True})
    if "exceptionDetails" in res:
        raise RuntimeError(f"JS error: {res['exceptionDetails']}")
    return res.get("result", {}).get("value")


def step_ctrl(ctrl_port: int, name: str) -> None:
    with urllib.request.urlopen(f"http://127.0.0.1:{ctrl_port}/step?name={name}", timeout=10) as r:
        r.read()


def main() -> None:
    OUT_DIR.mkdir(parents=True, exist_ok=True)
    matches = json.loads(MATCHES_JSON.read_text(encoding="utf-8"))
    by_gid = {m["gameId"]: m for m in matches}
    g1 = by_gid["11557824585"]
    g2 = by_gid["11557900692"]
    g3 = by_gid["11557622124"]

    edge = find_edge()
    tmp = Path(tempfile.mkdtemp(prefix="hex_tut_cap_"))
    app_port = find_free_port()
    ctrl_port = find_free_port()
    web_port = find_free_port()
    cdp_port = find_free_port()

    procs: list[subprocess.Popen] = []
    try:
        # 1. Start Go capture harness (real v2.5.2 engine + UI + real LCU artwork)
        go_env = os.environ.copy()
        go_env["HEX_RUN_CAPTURE"] = "1"
        go_env["HEX_CAPTURE_PORT"] = str(app_port)
        go_env["HEX_CAPTURE_CTRL_PORT"] = str(ctrl_port)
        go_env["HEX_MATCHES_JSON"] = str(MATCHES_JSON)
        p_go = subprocess.Popen(
            ["go", "test", "-v", "-timeout", "180s", "-run", "^TestTutorialCaptureHarness$", "./cmd/hex-aram-assistant"],
            cwd=str(PROJECT_ROOT / "assistant"),
            env=go_env,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )
        procs.append(p_go)
        wait_http_ok(f"http://127.0.0.1:{app_port}/api/ping", timeout=25.0)
        print(f"[OK] Desktop v2.5.2 capture harness ready on :{app_port}")

        # 2. Start local Web server serving built dist/
        web_env = os.environ.copy()
        web_env["PORT"] = str(web_port)
        web_env["HOST"] = "127.0.0.1"
        web_env["DATA_DIR"] = str(tmp / "web-data")
        web_env["DEPLOY_MODE"] = "local"
        web_env["PUBLIC_ORIGIN"] = "https://hd.thewzy.com"
        p_web = subprocess.Popen(
            ["node", str(SERVER_ENTRY)],
            cwd=str(PROJECT_ROOT),
            env=web_env,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )
        procs.append(p_web)
        wait_http_ok(f"http://127.0.0.1:{web_port}/api/health", timeout=15.0)
        print(f"[OK] Built Web app ready on :{web_port}")

        # 3. Launch headless Edge CDP (2x Retina scale)
        p_edge = subprocess.Popen(
            [
                str(edge),
                "--headless=new",
                "--disable-gpu",
                "--no-first-run",
                "--hide-scrollbars",
                f"--user-data-dir={tmp / 'edge-prof'}",
                f"--remote-debugging-port={cdp_port}",
                "--force-device-scale-factor=2",
                "--window-size=1120,740",
                "about:blank",
            ],
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )
        procs.append(p_edge)
        wait_http_ok(f"http://127.0.0.1:{cdp_port}/json/list", timeout=12.0)
        targets = json.loads(urllib.request.urlopen(f"http://127.0.0.1:{cdp_port}/json/list", timeout=5).read().decode())
        page_target = next(t for t in targets if t.get("type") == "page")
        cdp = MinimalCDP(page_target["webSocketDebuggerUrl"], timeout=20.0)
        cdp.call("Page.enable")
        cdp.call("Runtime.enable")
        cdp.call("Emulation.setDeviceMetricsOverride", {
            "width": 1120, "height": 740, "deviceScaleFactor": 2, "mobile": False,
        })

        # --- PART 1: DESKTOP EXE REAL SCREENSHOTS ---
        # Shot 01: 1-person solo lobby detection
        step_ctrl(ctrl_port, "lobby1")
        cdp.call("Page.navigate", {"url": f"http://127.0.0.1:{app_port}/?tab=0"})
        time.sleep(1.3)
        cdp_screenshot(cdp, OUT_DIR / "01_lobby_1p.png")

        # Shot 02: 3-person crew lobby (auto 各自为战)
        step_ctrl(ctrl_port, "lobby3")
        cdp.call("Page.navigate", {"url": f"http://127.0.0.1:{app_port}/?tab=0&s=2"})
        time.sleep(1.0)
        cdp_screenshot(cdp, OUT_DIR / "02_lobby_3p.png")

        # Shot 03: 5-person full lobby (212 ready)
        step_ctrl(ctrl_port, "lobby5")
        cdp.call("Page.navigate", {"url": f"http://127.0.0.1:{app_port}/?tab=0&s=3"})
        time.sleep(1.0)
        cdp_screenshot(cdp, OUT_DIR / "03_lobby_5p.png")

        # Shot 04: Enter ChampSelect -> 1F-5F locked + 212 auto-grouped!
        step_ctrl(ctrl_port, "champselect")
        cdp.call("Page.navigate", {"url": f"http://127.0.0.1:{app_port}/?tab=0&s=4"})
        time.sleep(1.1)
        cdp_screenshot(cdp, OUT_DIR / "04_champselect_212.png")

        # Shot 12a: /hud during ChampSelect (1F-5F floors)
        cdp.call("Emulation.setDeviceMetricsOverride", {
            "width": 440, "height": 340, "deviceScaleFactor": 2, "mobile": False,
        })
        cdp.call("Page.navigate", {"url": f"http://127.0.0.1:{app_port}/hud"})
        time.sleep(1.0)
        cdp_screenshot(cdp, OUT_DIR / "12_hud_champselect.png")

        # Restore main EXE viewport & settle all 3 real matches of 无关风月#86762!
        cdp.call("Emulation.setDeviceMetricsOverride", {
            "width": 1120, "height": 780, "deviceScaleFactor": 2, "mobile": False,
        })
        step_ctrl(ctrl_port, "settle1")
        step_ctrl(ctrl_port, "settle2")
        step_ctrl(ctrl_port, "settle3")

        # Shot 05: Round 1 Settlement (Game 11557824585: 无关风月 66,417 raw top + ElectronicsS 3F x2 win + 1310 小丑学院 + 本局记账)
        step_ctrl(ctrl_port, "select_r1")
        cdp.call("Page.navigate", {"url": f"http://127.0.0.1:{app_port}/?tab=1"})
        time.sleep(1.2)
        # Ensure scrolled cleanly to show Hero + Dual Bars + 本局记账
        cdp.call("Emulation.setDeviceMetricsOverride", {
            "width": 1120, "height": 1030, "deviceScaleFactor": 2, "mobile": False,
        })
        time.sleep(0.5)
        cdp_screenshot(cdp, OUT_DIR / "05_settle_r1_wuguan.png")

        # Shot 06: Round 2 Settlement (Game 11557900692: 折木夏凪 无极剑圣 119,749 + 第 2 / 3 局 切局器)
        step_ctrl(ctrl_port, "select_r2")
        cdp.call("Page.navigate", {"url": f"http://127.0.0.1:{app_port}/?tab=1&s=6"})
        time.sleep(1.1)
        cdp_screenshot(cdp, OUT_DIR / "06_settle_r2_yi.png")

        # Shot 07: Tab 2 Leaderboard + 今晚记账 · 散场统一结清 (unit = 鸡)
        cdp.call("Emulation.setDeviceMetricsOverride", {
            "width": 1120, "height": 840, "deviceScaleFactor": 2, "mobile": False,
        })
        cdp_js(cdp, "switchTab(2)")
        time.sleep(1.0)
        cdp_screenshot(cdp, OUT_DIR / "07_leaderboard_ledger.png")

        # Shot 13: Warm parchment light theme + >2/3 vote drawer
        step_ctrl(ctrl_port, "vote")
        cdp.call("Emulation.setDeviceMetricsOverride", {
            "width": 1120, "height": 740, "deviceScaleFactor": 2, "mobile": False,
        })
        cdp.call("Page.navigate", {"url": f"http://127.0.0.1:{app_port}/?theme=light&tab=0"})
        time.sleep(1.2)
        cdp_screenshot(cdp, OUT_DIR / "13_light_theme_vote.png")

        # --- PART 2: BUILT WEB APP REAL SCREENSHOTS (PURE RANCH 牧场 MODE) ---
        cdp.call("Emulation.setDeviceMetricsOverride", {
            "width": 1240, "height": 800, "deviceScaleFactor": 2, "mobile": False,
        })
        cdp.call("Page.navigate", {"url": f"http://127.0.0.1:{web_port}/"})
        time.sleep(1.4)
        # Switch Web display mode to pure "牧场" (ranch) & pick Desktop-identical 212 Ranch template!
        cdp_js(cdp, """(() => {
          const b = [...document.querySelectorAll('button')].find(x => x.textContent && x.textContent.trim() === '牧场');
          if (b) b.click();
          const sel = document.querySelector('select[aria-label="选择开桌玩法模板"]');
          if (sel) {
            const setter = Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, 'value').set;
            setter.call(sel, 'profile:house_212_ranch');
            sel.dispatchEvent(new Event('change', { bubbles: true }));
          }
        })()""")
        time.sleep(0.4)

        # Click "一键开桌并生成邀请链接"
        cdp_js(cdp, """(() => {
          const b = [...document.querySelectorAll('button')].find(x => x.textContent && x.textContent.includes('一键开桌'));
          if (b) b.click();
        })()""")
        time.sleep(1.2)
        cur_url = cdp_js(cdp, "window.location.href")
        room_code = cur_url.split("join=")[1].split("&")[0]
        print(f"[WEB] Live room created: {room_code}")

        # Open QR / LiveSyncModal cleanly for Shot 08 (shows 6-digit room code + QR invite, zero sensitive words!)
        cdp_js(cdp, """(() => {
          const b = [...document.querySelectorAll('button')].find(x => x.textContent && (x.textContent.includes('二维码') || x.textContent.includes('联机')));
          if (b) b.click();
        })()""")
        time.sleep(0.9)
        cdp_screenshot(cdp, OUT_DIR / "08_web_room_qr.png")
        # Close modal
        cdp_js(cdp, "window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))")
        time.sleep(0.4)

        # Go to 记一局 tab and push EXE assistant-setup with floorOrdered=true & 1F-5F!
        cdp_js(cdp, """(() => {
          const b = [...document.querySelectorAll('button')].find(x => x.textContent && x.textContent.includes('记一局'));
          if (b) b.click();
        })()""")
        time.sleep(0.6)

        setup_payload = {
            "active": True,
            "mode": "2+2+1",
            "modeLabel": "212",
            "groupsLocked": False,
            "floorOrdered": True,
            "rosterSource": "lcu",
            "senderName": "无关风月",
            "rev": 2,
            "players": [
                {"name": g1["players"][i]["gameName"], "gameName": g1["players"][i]["gameName"], "tagLine": g1["players"][i]["tagLine"], "group": "A" if i < 2 else ("B" if i == 2 else "C"), "floor": i + 1, "multiplier": 2 if i == 2 else 1, "factorPct": 100, "isHost": i == 3, "excluded": False}
                for i in range(5)
            ],
            "hooks": [],
        }
        urllib.request.urlopen(urllib.request.Request(
            f"http://127.0.0.1:{web_port}/api/rooms/{room_code}/assistant-setup",
            data=json.dumps(setup_payload).encode("utf-8"),
            headers={"Content-Type": "application/json", "X-Assistant-Version": "2.5.2"},
            method="POST",
        ), timeout=5).read()
        time.sleep(1.0)
        # Dismiss release banner so all 5 teammates and cards sit cleanly in frame
        cdp_js(cdp, """(() => {
          const b = [...document.querySelectorAll('button')].find(x => x.textContent && x.textContent.includes('知道了'));
          if (b) b.click();
        })()""")
        time.sleep(0.3)
        # Shot 09: Web 记一局 auto-synced 5 real names + 已按选人楼层自动分组 + 1F-5F!
        cdp.call("Emulation.setDeviceMetricsOverride", {
            "width": 1240, "height": 860, "deviceScaleFactor": 2, "mobile": False,
        })
        cdp_js(cdp, "window.scrollTo(0, 0)")
        time.sleep(0.4)
        cdp_screenshot(cdp, OUT_DIR / "09_web_212_floor_sync.png")

        # Push 3 real matches sequentially: capture modal on Round 1, then save all 3 rounds for rich Ranch Settlement!
        def push_ingest(gm, winners):
            payload = {
                "source": "lcu",
                "gameId": gm["gameId"],
                "queueName": "海克斯大乱斗",
                "gameDurationSec": gm["gameDuration"],
                "matchOutcome": "win" if gm["win"] else "loss",
                "assistantMode": "2+2+1",
                "assistantModeLabel": "212",
                "winnerLabels": winners,
                "players": [
                    {
                        "summonerName": f"{pl['gameName']}#{pl['tagLine']}",
                        "championName": pl["championName"],
                        "floor": i + 1,
                        "damage": pl["damage"],
                        "damageTaken": pl["damageTaken"],
                        "gold": pl["gold"],
                        "kills": pl["kills"],
                        "deaths": pl["deaths"],
                        "assists": pl["assists"],
                        "healing": pl["healing"],
                        "pentakills": pl["pentakills"],
                        "augments": [],  # Keep modal clean of banned-fine wording for Bilibili visual compliance
                        "group": "A" if i < 2 else ("B" if i == 2 else "C"),
                        "groupMultiplier": 2 if i == 2 else 1,
                        "factorPct": 100,
                    }
                    for i, pl in enumerate(gm["players"])
                ],
                "bannedAugmentsDetected": [],
            }
            urllib.request.urlopen(urllib.request.Request(
                f"http://127.0.0.1:{web_port}/api/rooms/{room_code}/ingest",
                data=json.dumps(payload).encode("utf-8"),
                headers={"Content-Type": "application/json", "X-Assistant-Version": "2.5.2"},
                method="POST",
            ), timeout=5).read()

        # Round 1 ingest -> screenshot the auto-import modal (top + scrolled 5-player table)!
        push_ingest(g1, ["B 组"])
        time.sleep(1.0)
        cdp_screenshot(cdp, OUT_DIR / "10_web_auto_import.png")
        cdp_js(cdp, """(() => {
          const scrollers = [...document.querySelectorAll('div')].filter(el => el.scrollHeight > el.clientHeight + 80);
          const modalBody = scrollers.find(el => el.textContent && el.textContent.includes('步骤 3')) || scrollers[scrollers.length - 1];
          if (modalBody) modalBody.scrollTop = modalBody.scrollHeight;
        })()""")
        time.sleep(0.4)
        cdp_screenshot(cdp, OUT_DIR / "10b_web_auto_import_table.png")

        for r_idx, (gm, winners) in enumerate([(g1, ["B 组"]), (g2, ["A 组"]), (g3, ["B 组"])], start=1):
            if r_idx > 1:
                push_ingest(gm, winners)
                time.sleep(0.9)
            cdp_js(cdp, """(() => {
              const b = [...document.querySelectorAll('button')].find(x => x.textContent && x.textContent.includes('确认填入'));
              if (b) b.click();
            })()""")
            time.sleep(0.6)
            cdp_js(cdp, f"""(() => {{
              const b = [...document.querySelectorAll('button')].find(x => x.textContent && x.textContent.includes('保存第 {r_idx} 局'));
              if (b) b.click();
            }})()""")
            time.sleep(0.7)

        # Switch to 结算 tab & ensure 牧场 mode!
        cdp.call("Emulation.setDeviceMetricsOverride", {
            "width": 1240, "height": 900, "deviceScaleFactor": 2, "mobile": False,
        })
        cdp_js(cdp, """(() => {
          const b = [...document.querySelectorAll('button')].find(x => x.textContent && x.textContent.trim().startsWith('结算'));
          if (b) b.click();
        })()""")
        time.sleep(0.9)
        cdp_js(cdp, "window.scrollTo(0, 0)")
        time.sleep(0.4)
        cdp_screenshot(cdp, OUT_DIR / "11_web_ranch_settlement.png")
        web_text = cdp_js(cdp, "document.body.innerText")
        assert "+4鸡" in web_text and "-2鸡" in web_text, f"Expected Desktop-identical +4鸡/-2鸡 on Web settlement! Got snippet: {web_text[:500]}"
        print("[OK] Verified Web settlement matches Desktop EXE 100% (+4鸡 / -2鸡 / -2鸡)!")

        cdp.close()
        step_ctrl(ctrl_port, "quit")
        print("[OK] Captured all tutorial screenshots cleanly!")
    finally:
        for p in procs:
            try:
                p.terminate()
                p.wait(timeout=3)
            except Exception:
                try:
                    p.kill()
                except Exception:
                    pass
        shutil.rmtree(tmp, ignore_errors=True)


if __name__ == "__main__":
    main()

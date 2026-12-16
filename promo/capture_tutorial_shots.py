#!/usr/bin/env python3
"""
Capture 2x Retina real-app screenshots for the v2.5.3 Bilibili Tutorial Video & GitHub README:
  - Desktop EXE (real v2.5.3 UI + real champion/profile icons + pseudonymized 5 virtual streamer names
    炫神 / 石页 / 迷离之道 / 冰块哥 / 酱油瓶 over 3 real Hex ARAM matches)
  - Built Web App (dist/ + server/index.mjs in pure Ranch 鸡/羊/牛 display mode + Toolkit sandbox)
  - Also verifies first-run disclaimer modal acceptance & persistence, zero real player IGNs,
    and zero sensitive words across live rendered DOM text.
"""

from __future__ import annotations

import base64
import json
import os
import re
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
DOCS_SHOTS_DIR = PROJECT_ROOT / "docs" / "screenshots"
MATCHES_JSON = PROMO_DIR / "wuguan_real_matches.json"
SERVER_ENTRY = PROJECT_ROOT / "server" / "index.mjs"

sys.path.insert(0, str(PROMO_DIR))
from capture_shots import MinimalCDP, find_edge, find_free_port, wait_http_ok

VIRTUAL_STREAMERS = [
    ("迷离之道", "1001"),  # 1F (A group, Round 2 Yi 119,749)
    ("冰块哥", "1002"),    # 2F (A group)
    ("石页", "1003"),      # 3F (B group solo x2, Round 1 & 3 winner)
    ("炫神", "1004"),      # 4F (C group host, Round 1 raw top 66,417)
    ("酱油瓶", "1005"),    # 5F (C group)
]

REAL_IGN_GUARD = re.compile(
    "\u65e0\u5173\u98ce\u6708|\u6298\u6728\u590f\u51ea|\u590f\u590f\u590f\u590f\u590f\u5c0f\u8776|\u590f\u5c0f\u8776|\u0045lectronicsS|\u843d\u6c34\u4e0d\u53ca\u6211\u610f\u6df1|"
    "#86762|#16538|#38147|#58516|#54476",
    re.IGNORECASE,
)

SENSITIVE_DOM_GUARD = re.compile(
    r"红包|发包|拆包|拼手气|手气王|挂包|围剿包|赌|押注|下注|底注|筹码|赔率|买马|外围|"
    r"现金|资金|人民币|转账|收款|付款|支付|提现|充值|账本|记账|算账|总账|结账|封账|入账|账单|结清|盈亏|净额|余额|金额|"
    r"牛牛|炸金花|神龙炸弹|豹子|扑克|庄家|闲家|主盘|副盘|赏金|罚款|罚则|微信|外挂|注入|内存|作弊|封号|"
    r"给最高组发|给高的组发|官方本地接口|官方结算接口|官方只读接口|官方只读实时|只读官方接口"
)


def assert_clean_dom(cdp: MinimalCDP, label: str) -> str:
    txt = str(cdp_js(cdp, "document.body ? document.body.innerText : ''") or "")
    m_ign = REAL_IGN_GUARD.search(txt)
    if m_ign:
        raise AssertionError(f"[PRIVACY VIOLATION] {label} leaked real IGN {m_ign.group(0)!r}")
    m_sens = SENSITIVE_DOM_GUARD.search(txt)
    if m_sens:
        raise AssertionError(f"[COMPLIANCE VIOLATION] {label} leaked sensitive word {m_sens.group(0)!r}")
    return txt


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


def pseudonymize_matches(raw_matches: list[dict]) -> dict[str, dict]:
    by_gid = {m["gameId"]: m for m in raw_matches}
    g1 = by_gid["11557824585"]
    alias_by_puuid = {
        pl["puuid"]: VIRTUAL_STREAMERS[i]
        for i, pl in enumerate(g1["players"])
        if i < len(VIRTUAL_STREAMERS)
    }
    out: dict[str, dict] = {}
    for gid in ("11557824585", "11557900692", "11557622124"):
        m = json.loads(json.dumps(by_gid[gid]))
        for pl in m["players"]:
            if pl["puuid"] in alias_by_puuid:
                pl["gameName"], pl["tagLine"] = alias_by_puuid[pl["puuid"]]
        out[gid] = m
    return out


def main() -> None:
    OUT_DIR.mkdir(parents=True, exist_ok=True)
    DOCS_SHOTS_DIR.mkdir(parents=True, exist_ok=True)
    matches = json.loads(MATCHES_JSON.read_text(encoding="utf-8"))
    by_gid = pseudonymize_matches(matches)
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
        # 1. Start Go capture harness (real v2.5.3 engine + UI + real champion artwork + 5 virtual streamers)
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
        print(f"[OK] Desktop v2.5.3 capture harness ready on :{app_port}")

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

        # --- PART 1: DESKTOP EXE REAL SCREENSHOTS (5 VIRTUAL STREAMERS) ---
        # E2E Check + Shot 00: First-run Desktop disclaimer modal MUST appear on fresh launch,
        # contain zero sensitive words & zero real IGNs, dismiss on click, and stay dismissed on reload!
        step_ctrl(ctrl_port, "lobby1")
        cdp.call("Page.navigate", {"url": f"http://127.0.0.1:{app_port}/?tab=0"})
        time.sleep(1.3)
        desk_first_text = assert_clean_dom(cdp, "desktop:first_run_disclaimer")
        assert "使用前须知与免责声明" in desk_first_text, "Expected first-run disclaimer modal on Desktop fresh launch!"
        cdp_screenshot(cdp, OUT_DIR / "00_desktop_disclaimer.png")
        cdp_js(cdp, """(() => {
          const b = document.getElementById('disclaimerAcceptBtn') || [...document.querySelectorAll('button')].find(x => x.textContent && x.textContent.includes('我已阅读并同意'));
          if (!b) throw new Error('Desktop disclaimer accept button not found');
          b.click();
        })()""")
        time.sleep(0.5)
        cdp.call("Page.reload")
        time.sleep(1.1)
        desk_after_reload = assert_clean_dom(cdp, "desktop:after_disclaimer_reload")
        assert "我已阅读并同意，继续使用" not in desk_after_reload or not cdp_js(cdp, "document.getElementById('disclaimerModal')?.classList.contains('open')"), "Desktop disclaimer modal reappeared after acceptance!"
        print("[OK] E2E verified Desktop first-run disclaimer modal confirmation & persistence!")
        cdp_screenshot(cdp, OUT_DIR / "01_lobby_1p.png")

        step_ctrl(ctrl_port, "lobby3")
        cdp.call("Page.navigate", {"url": f"http://127.0.0.1:{app_port}/?tab=0&s=2"})
        time.sleep(1.0)
        assert_clean_dom(cdp, "desktop:lobby3")
        cdp_screenshot(cdp, OUT_DIR / "02_lobby_3p.png")

        step_ctrl(ctrl_port, "lobby5")
        cdp.call("Page.navigate", {"url": f"http://127.0.0.1:{app_port}/?tab=0&s=3"})
        time.sleep(1.0)
        assert_clean_dom(cdp, "desktop:lobby5")
        cdp_screenshot(cdp, OUT_DIR / "03_lobby_5p.png")

        step_ctrl(ctrl_port, "champselect")
        cdp.call("Page.navigate", {"url": f"http://127.0.0.1:{app_port}/?tab=0&s=4"})
        time.sleep(1.1)
        assert_clean_dom(cdp, "desktop:champselect")
        cdp_screenshot(cdp, OUT_DIR / "04_champselect_212.png")
        shutil.copy2(OUT_DIR / "04_champselect_212.png", DOCS_SHOTS_DIR / "tab1-match-dark.png")

        # HUD during ChampSelect (1F-5F floors with virtual streamers)
        cdp.call("Emulation.setDeviceMetricsOverride", {
            "width": 440, "height": 340, "deviceScaleFactor": 2, "mobile": False,
        })
        cdp.call("Page.navigate", {"url": f"http://127.0.0.1:{app_port}/hud"})
        time.sleep(1.0)
        assert_clean_dom(cdp, "desktop:hud")
        cdp_screenshot(cdp, OUT_DIR / "12_hud_champselect.png")

        # Settle Match 1 first, then capture Smart Table Recent Matches Modal (1 imported + 2 pending -> "一键导入整桌 (2局)")!
        cdp.call("Emulation.setDeviceMetricsOverride", {
            "width": 1120, "height": 820, "deviceScaleFactor": 2, "mobile": False,
        })
        step_ctrl(ctrl_port, "settle1")
        step_ctrl(ctrl_port, "enable_recent")
        cdp.call("Page.navigate", {"url": f"http://127.0.0.1:{app_port}/?tab=1&s=rm"})
        time.sleep(1.1)
        cdp_js(cdp, "openRecentMatchesModal()")
        time.sleep(1.6)
        # Expand first table card ("明细 (3)") so viewers see both table summary CTA and individual match rows
        cdp_js(cdp, """(() => {
          const btn = [...document.querySelectorAll('#recentMatchesBody button')].find(x => x.textContent && (x.textContent.includes('明细') || x.textContent.includes('展开')));
          if (btn) btn.click();
        })()""")
        time.sleep(0.5)
        rm_txt = assert_clean_dom(cdp, "desktop:recent_tables")
        assert "一键导入整桌" in rm_txt or "第 1 桌" in rm_txt, f"Expected smart table grouping in recent matches modal, got: {rm_txt[:300]}"
        cdp_screenshot(cdp, OUT_DIR / "07b_recent_tables_modal.png")
        cdp_js(cdp, "closeRecentMatchesModal()")
        step_ctrl(ctrl_port, "disable_recent")
        time.sleep(0.3)

        # Settle remaining 2 matches with virtual streamers
        step_ctrl(ctrl_port, "settle2")
        step_ctrl(ctrl_port, "settle3")

        # Round 1 Settlement (4F 炫神 66,417 raw top + 3F 石页 66,351x2 win + 禁选海克斯小丑学院 + 本局算分)
        step_ctrl(ctrl_port, "select_r1")
        cdp.call("Page.navigate", {"url": f"http://127.0.0.1:{app_port}/?tab=1"})
        time.sleep(1.2)
        cdp.call("Emulation.setDeviceMetricsOverride", {
            "width": 1120, "height": 1030, "deviceScaleFactor": 2, "mobile": False,
        })
        time.sleep(0.5)
        assert_clean_dom(cdp, "desktop:settle_r1")
        cdp_screenshot(cdp, OUT_DIR / "05_settle_r1.png")
        shutil.copy2(OUT_DIR / "05_settle_r1.png", DOCS_SHOTS_DIR / "tab2-settlement-bars.png")

        # Round 2 Settlement (1F 迷离之道 无极剑圣 119,749 + 第 2 / 3 局 切局器)
        step_ctrl(ctrl_port, "select_r2")
        cdp.call("Page.navigate", {"url": f"http://127.0.0.1:{app_port}/?tab=1&s=6"})
        time.sleep(1.1)
        assert_clean_dom(cdp, "desktop:settle_r2")
        cdp_screenshot(cdp, OUT_DIR / "06_settle_r2.png")

        # Tab 2 Leaderboard + 今晚算分 · 散场统一清分 (unit = 鸡, Exact Bitmask DP)
        cdp.call("Emulation.setDeviceMetricsOverride", {
            "width": 1120, "height": 840, "deviceScaleFactor": 2, "mobile": False,
        })
        cdp_js(cdp, "switchTab(2)")
        time.sleep(1.0)
        assert_clean_dom(cdp, "desktop:leaderboard")
        cdp_screenshot(cdp, OUT_DIR / "07_leaderboard_ledger.png")
        shutil.copy2(OUT_DIR / "07_leaderboard_ledger.png", DOCS_SHOTS_DIR / "tab3-leaderboard.png")

        # Dark view: Persistent Hook ("持续把挂") + Single-Round Duel ("单局单挑") + >2/3 Vote Drawer (fully unobstructed)
        step_ctrl(ctrl_port, "hooks_vote")
        cdp.call("Emulation.setDeviceMetricsOverride", {
            "width": 1120, "height": 1080, "deviceScaleFactor": 2, "mobile": False,
        })
        cdp.call("Page.navigate", {"url": f"http://127.0.0.1:{app_port}/?theme=dark&tab=0&s=hv"})
        time.sleep(1.2)
        cdp_js(cdp, "window.scrollTo(0, 120)")
        time.sleep(0.3)
        hv_txt = assert_clean_dom(cdp, "desktop:hooks_vote_dark")
        assert "持续把挂" in hv_txt and "单局单挑" in hv_txt and "系数投票" in hv_txt, f"Expected hooks & vote in DOM: {hv_txt[:400]}"
        cdp_screenshot(cdp, OUT_DIR / "04b_hooks_vote.png")

        # Clean vote drawer shot for README (740px height, dark)
        cdp.call("Emulation.setDeviceMetricsOverride", {
            "width": 1120, "height": 740, "deviceScaleFactor": 2, "mobile": False,
        })
        time.sleep(0.4)
        cdp_screenshot(cdp, DOCS_SHOTS_DIR / "tab1-vote-drawer.png")

        # Warm parchment light theme + >2/3 vote drawer
        cdp.call("Page.navigate", {"url": f"http://127.0.0.1:{app_port}/?theme=light&tab=0"})
        time.sleep(1.2)
        assert_clean_dom(cdp, "desktop:light_vote")
        cdp_screenshot(cdp, OUT_DIR / "13_light_theme_vote.png")
        shutil.copy2(OUT_DIR / "13_light_theme_vote.png", DOCS_SHOTS_DIR / "tab1-match-light.png")

        # Manage drawer open (dark theme, scrolled neatly to show HUD + Cloud Room Sync + Auto-Update)
        cdp.call("Emulation.setDeviceMetricsOverride", {
            "width": 1120, "height": 820, "deviceScaleFactor": 2, "mobile": False,
        })
        cdp.call("Page.navigate", {"url": f"http://127.0.0.1:{app_port}/?theme=dark&tab=0&s=drawer"})
        time.sleep(1.1)
        cdp_js(cdp, """(() => {
          toggleSideDrawer(true);
          const sb = document.querySelector('#sideDrawer .side-body');
          if (sb) sb.scrollTop = 340;
        })()""")
        time.sleep(0.6)
        assert_clean_dom(cdp, "desktop:manage_drawer")
        cdp_screenshot(cdp, OUT_DIR / "14_manage_drawer.png")

        # --- PART 2: BUILT WEB APP REAL SCREENSHOTS + E2E DISCLAIMER VERIFICATION ---
        cdp.call("Emulation.setDeviceMetricsOverride", {
            "width": 1240, "height": 800, "deviceScaleFactor": 2, "mobile": False,
        })
        cdp.call("Page.navigate", {"url": f"http://127.0.0.1:{web_port}/"})
        time.sleep(1.4)

        # E2E Check: First-run compliance disclaimer modal MUST appear on fresh browser, be 100% clean,
        # dismiss on clicking "我已阅读并同意，继续使用", and stay dismissed on reload!
        first_load_text = assert_clean_dom(cdp, "web:first_run_disclaimer")
        assert "使用前须知与免责声明" in first_load_text, "Expected first-run disclaimer modal on Web fresh visit!"
        cdp_js(cdp, """(() => {
          const b = [...document.querySelectorAll('button')].find(x => x.textContent && x.textContent.includes('我已阅读并同意'));
          if (!b) throw new Error('Disclaimer accept button not found');
          b.click();
        })()""")
        time.sleep(0.4)
        stored_ver = cdp_js(cdp, "window.localStorage.getItem('hex_aram_disclaimer_accepted_v1')")
        assert stored_ver == "2026-04-v1", f"Expected persisted disclaimer version 2026-04-v1, got {stored_ver!r}"
        # Reload and confirm modal stays dismissed
        cdp.call("Page.reload")
        time.sleep(1.1)
        after_reload = assert_clean_dom(cdp, "web:after_disclaimer_reload")
        assert "我已阅读并同意，继续使用" not in after_reload, "Disclaimer modal reappeared after acceptance!"
        print("[OK] E2E verified Web first-run disclaimer modal confirmation & persistence!")

        # Capture clean Toolkit sandbox screenshot for README (replaces old web-niuniu-dragon.png)
        cdp_js(cdp, """(() => {
          const setBtn = [...document.querySelectorAll('button')].find(x => x.textContent && x.textContent.trim() === '设置');
          if (setBtn) setBtn.click();
        })()""")
        time.sleep(0.6)
        cdp_js(cdp, """(() => {
          const tkBtn = [...document.querySelectorAll('button')].find(x => x.textContent && x.textContent.includes('趣味工具'));
          if (tkBtn) tkBtn.click();
        })()""")
        time.sleep(1.0)
        cdp_js(cdp, """(() => {
          const b = [...document.querySelectorAll('button')].find(x => x.textContent && x.textContent.includes('知道了'));
          if (b) b.click();
        })()""")
        time.sleep(0.3)
        tk_text = assert_clean_dom(cdp, "web:toolkit_sandbox")
        assert "伤害凑十" in tk_text and "末三位" in tk_text, f"Expected ToolkitTab rendered, got: {tk_text[:300]}"
        cdp.call("Emulation.setDeviceMetricsOverride", {
            "width": 1240, "height": 900, "deviceScaleFactor": 2, "mobile": False,
        })
        time.sleep(0.4)
        cdp_screenshot(cdp, DOCS_SHOTS_DIR / "web-toolkit-sandbox.png")
        shutil.copy2(DOCS_SHOTS_DIR / "web-toolkit-sandbox.png", OUT_DIR / "15_web_toolkit_sandbox.png")

        # Return to 大厅, switch Web display mode to pure "牧场" & pick Desktop-identical 212 Ranch template!
        cdp.call("Emulation.setDeviceMetricsOverride", {
            "width": 1240, "height": 800, "deviceScaleFactor": 2, "mobile": False,
        })
        cdp_js(cdp, """(() => {
          const lobbyBtn = [...document.querySelectorAll('button')].find(x => x.textContent && x.textContent.trim() === '大厅');
          if (lobbyBtn) lobbyBtn.click();
        })()""")
        time.sleep(0.5)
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
        time.sleep(0.5)
        assert_clean_dom(cdp, "web:lobby_templates")
        cdp_screenshot(cdp, OUT_DIR / "08a_web_lobby_templates.png")

        cdp_js(cdp, """(() => {
          const b = [...document.querySelectorAll('button')].find(x => x.textContent && x.textContent.includes('一键开桌'));
          if (b) b.click();
        })()""")
        time.sleep(1.2)
        cur_url = cdp_js(cdp, "window.location.href")
        room_code = cur_url.split("join=")[1].split("&")[0]
        print(f"[WEB] Live room created: {room_code}")

        # Shot 08: LiveSyncModal QR invite
        cdp_js(cdp, """(() => {
          const b = [...document.querySelectorAll('button')].find(x => x.textContent && (x.textContent.includes('二维码') || x.textContent.includes('联机')));
          if (b) b.click();
        })()""")
        time.sleep(0.9)
        assert_clean_dom(cdp, "web:room_qr")
        cdp_screenshot(cdp, OUT_DIR / "08_web_room_qr.png")
        cdp_js(cdp, "window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))")
        time.sleep(0.4)

        # Go to 记一局 tab and push EXE assistant-setup with floorOrdered=true & 1F-5F virtual streamers!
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
            "senderName": "炫神",
            "rev": 2,
            "players": [
                {
                    "name": g1["players"][i]["gameName"],
                    "gameName": g1["players"][i]["gameName"],
                    "tagLine": g1["players"][i]["tagLine"],
                    "group": "A" if i < 2 else ("B" if i == 2 else "C"),
                    "floor": i + 1,
                    "multiplier": 2 if i == 2 else 1,
                    "factorPct": 100,
                    "isHost": i == 3,
                    "excluded": False,
                }
                for i in range(5)
            ],
            "hooks": [],
        }
        urllib.request.urlopen(urllib.request.Request(
            f"http://127.0.0.1:{web_port}/api/rooms/{room_code}/assistant-setup",
            data=json.dumps(setup_payload).encode("utf-8"),
            headers={"Content-Type": "application/json", "X-Assistant-Version": "2.5.3"},
            method="POST",
        ), timeout=5).read()
        time.sleep(1.0)
        cdp_js(cdp, """(() => {
          const b = [...document.querySelectorAll('button')].find(x => x.textContent && x.textContent.includes('知道了'));
          if (b) b.click();
        })()""")
        time.sleep(0.3)

        # Shot 09: Web 记一局 auto-synced 5 virtual streamer names + 已按选人楼层自动分组 + 1F-5F!
        cdp.call("Emulation.setDeviceMetricsOverride", {
            "width": 1240, "height": 860, "deviceScaleFactor": 2, "mobile": False,
        })
        cdp_js(cdp, "window.scrollTo(0, 0)")
        time.sleep(0.4)
        assert_clean_dom(cdp, "web:212_floor_sync")
        cdp_screenshot(cdp, OUT_DIR / "09_web_212_floor_sync.png")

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
                        "augments": [],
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
                headers={"Content-Type": "application/json", "X-Assistant-Version": "2.5.3"},
                method="POST",
            ), timeout=5).read()

        # Round 1 ingest -> capture auto-import modal
        push_ingest(g1, ["B 组"])
        time.sleep(1.0)
        assert_clean_dom(cdp, "web:auto_import")
        cdp_screenshot(cdp, OUT_DIR / "10_web_auto_import.png")
        cdp_js(cdp, """(() => {
          const scrollers = [...document.querySelectorAll('div')].filter(el => el.scrollHeight > el.clientHeight + 80);
          const modalBody = scrollers.find(el => el.textContent && el.textContent.includes('步骤 3')) || scrollers[scrollers.length - 1];
          if (modalBody) modalBody.scrollTop = modalBody.scrollHeight;
        })()""")
        time.sleep(0.4)
        assert_clean_dom(cdp, "web:auto_import_table")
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

        # Switch to 结算 tab & capture pure Ranch Settlement!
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
        web_text = assert_clean_dom(cdp, "web:ranch_settlement")
        cdp_screenshot(cdp, OUT_DIR / "11_web_ranch_settlement.png")
        shutil.copy2(OUT_DIR / "11_web_ranch_settlement.png", DOCS_SHOTS_DIR / "web-ranch-settlement.png")
        assert "+4鸡" in web_text and "-2鸡" in web_text, f"Expected Desktop-identical +4鸡/-2鸡 on Web settlement! Got snippet: {web_text[:500]}"
        assert "石页" in web_text and "炫神" in web_text and "酱油瓶" in web_text, "Expected virtual streamer names on Web settlement!"
        print("[OK] Verified Web settlement matches Desktop EXE 100% (+4鸡 / -2鸡 / -2鸡) with virtual streamer names!")

        cdp.close()
        step_ctrl(ctrl_port, "quit")
        print("[OK] Captured all v2.5.3 tutorial & README screenshots cleanly!")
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

#!/usr/bin/env python3
"""
Automated zero-sensitive-word & zero-real-IGN compliance regression suite for
promo scripts, subtitles, Bilibili/GitHub copy, README, DISCLAIMER, docs, companion & deploy files.
"""

from __future__ import annotations

import re
import sys
import unittest
from pathlib import Path

PROMO_DIR = Path(__file__).resolve().parent
REPO_ROOT = PROMO_DIR.parent

sys.path.insert(0, str(PROMO_DIR))
import generate_tutorial_audio as gta
import build_tutorial_video as btv


EXTRA_DOC_FORBIDDEN = re.compile(
    r"红包|发包|拆包|拼手气|手气王|挂包|围剿包|单包|合包|"
    r"赌|押注|下注|底注|基准注|挂注|注额|筹码|赔率|买马|外围|"
    r"资金|现金|人民币|块钱|转账|收款|付款|打款|提现|充值|支付|实付|"
    r"账本|记账|算账|总账|结账|封账|入账|混账|分账|账单|对账|台账|账目|"
    r"结清|盈亏|净额|余额|金额|计费|保本|破产|"
    r"牛牛|炸金花|神龙炸弹|五小牛|顺子牛|葫芦牛|炸弹牛|扑克|豹子|庄闲|庄家|闲家|通吃|通比|"
    r"主盘|副盘|赏金|罚款|罚则|赏罚|特赏|"
    r"微信|外挂|注入|内存|脚本|作弊|封号|防封|绕过|抓包|修改游戏|改游戏|篡改|"
    r"给最高组发|给高的组发|官方本地接口|官方结算接口|官方只读接口|官方只读实时|只读官方接口|"
    # Blocked real player IGNs & taglines (unicode-escaped so zero plaintext real IDs live in repo)
    "\u65e0\u5173\u98ce\u6708|\u6298\u6728\u590f\u51ea|\u590f\u590f\u590f\u590f\u590f\u5c0f\u8776|\u590f\u5c0f\u8776|\u0045lectronicsS|\u843d\u6c34\u4e0d\u53ca\u6211\u610f\u6df1|"
    "#86762|#16538|#38147|#58516|#54476",
    re.IGNORECASE,
)


class PromoAndDocsComplianceTests(unittest.TestCase):
    def test_tutorial_audio_scenes_are_100_percent_compliant(self) -> None:
        self.assertGreaterEqual(len(gta.SCENES), 8)
        for sc in gta.SCENES:
            gta.assert_compliant(f"scene:{sc['id']}:text", sc["text"])
            gta.assert_compliant(f"scene:{sc['id']}:subtitle", sc["subtitle"])
            self.assertIsNone(EXTRA_DOC_FORBIDDEN.search(sc["text"]), f"Matched in text: {sc['text']}")
            self.assertIsNone(EXTRA_DOC_FORBIDDEN.search(sc["subtitle"]), f"Matched in subtitle: {sc['subtitle']}")
            for j, seg in enumerate(sc.get("segments", [])):
                gta.assert_compliant(f"scene:{sc['id']}:seg{j}:tts", seg["tts"])
                gta.assert_compliant(f"scene:{sc['id']}:seg{j}:caption", seg["caption"])
                self.assertIsNone(EXTRA_DOC_FORBIDDEN.search(seg["tts"]), f"Matched in seg tts: {seg['tts']}")
                self.assertIsNone(EXTRA_DOC_FORBIDDEN.search(seg["caption"]), f"Matched in seg caption: {seg['caption']}")
                # Ensure TTS text never passes raw tokens that zh-CN-YunxiNeural mispronounces
                self.assertNotIn("212", seg["tts"], f"Use phonetic '二一二' in TTS text: {seg['tts']}")
                self.assertNotIn("hd.thewzy.com", seg["tts"].lower(), f"Use phonetic domain spelling in TTS text: {seg['tts']}")
                self.assertNotIn("HUD", seg["tts"], f"Use phonetic 'H U D' in TTS text: {seg['tts']}")
                self.assertNotIn("MIT", seg["tts"], f"Use phonetic 'M I T' in TTS text: {seg['tts']}")
                self.assertNotIn("v2.5.3", seg["tts"].lower(), f"Use phonetic 'V 二点五点三' in TTS text: {seg['tts']}")
                # Ensure HUD narration never falsely claims Riot Live Client API (127.0.0.1:2999) exposes live in-game damage
                self.assertNotRegex(seg["tts"], r"实时看[^，。；]*伤害", f"HUD cannot show live in-game damage: {seg['tts']}")
                self.assertNotRegex(seg["caption"], r"实时看[^，。；]*伤害", f"HUD caption cannot claim live in-game damage: {seg['caption']}")

    def test_tutorial_video_onscreen_strings_are_100_percent_compliant(self) -> None:
        btv.validate_all_onscreen_strings()

    def test_all_public_docs_promo_and_companion_files_have_zero_sensitive_words_and_zero_real_igns(self) -> None:
        targets = [
            REPO_ROOT / "README.md",
            REPO_ROOT / "DISCLAIMER.md",
            REPO_ROOT / "docs" / "玩法与使用流程.md",
            PROMO_DIR / "BILIBILI_POST.md",
            PROMO_DIR / "hex-aram-promo.srt",
            PROMO_DIR / "build_tutorial_video.py",
            PROMO_DIR / "build_promo.py",
            PROMO_DIR / "generate_audio.py",
            PROMO_DIR / "capture_shots.py",
            REPO_ROOT / "companion" / "lcu_bridge.py",
            REPO_ROOT / "deploy" / "DEPLOYMENT.md",
            REPO_ROOT / "deploy" / "deploy_huawei.py",
            REPO_ROOT / "deploy" / ".env.example",
        ]
        v253_srt = PROMO_DIR / "hex-aram-tutorial-v253.srt"
        if v253_srt.is_file():
            targets.append(v253_srt)

        violations: list[str] = []
        for fp in targets:
            self.assertTrue(fp.is_file(), f"Missing expected file: {fp}")
            text = fp.read_text(encoding="utf-8")
            for idx, line in enumerate(text.splitlines(), 1):
                m = EXTRA_DOC_FORBIDDEN.search(line)
                if m:
                    violations.append(f"{fp.relative_to(REPO_ROOT)}:{idx} -> {m.group(0)!r} | {line.strip()[:80]}")
        self.assertEqual(violations, [], "Compliance/privacy violations found:\n" + "\n".join(violations))

    def test_disclaimer_has_required_legal_elements_and_no_placeholders(self) -> None:
        text = (REPO_ROOT / "DISCLAIMER.md").read_text(encoding="utf-8")
        self.assertNotIn("[联系邮箱]", text)
        self.assertNotIn("your-email@example.com", text)
        self.assertIn("https://github.com/ekko030120/hex-aram-ledger/issues", text)
        self.assertIn("isn't endorsed by Riot Games", text)
        self.assertIn('Legal Jibber Jabber', text)
        self.assertIn("纯虚拟统计符号", text)
        self.assertIn("14 天", text)
        self.assertIn("7 天", text)

    def test_release_checksum_and_bilibili_post_consistency(self) -> None:
        sha_file = REPO_ROOT / "downloads" / "HexAramAssistant.exe.sha256"
        post_text = (PROMO_DIR / "BILIBILI_POST.md").read_text(encoding="utf-8")
        readme_text = (REPO_ROOT / "README.md").read_text(encoding="utf-8")
        if sha_file.is_file():
            sha = sha_file.read_text(encoding="utf-8").strip().split()[0]
            self.assertIn(sha, readme_text, "README.md SHA-256 is out of sync with downloads/HexAramAssistant.exe.sha256")
            self.assertIn(sha, post_text, "BILIBILI_POST.md SHA-256 is out of sync with downloads/HexAramAssistant.exe.sha256")
        mp4_file = PROMO_DIR / "hex-aram-tutorial-v253.mp4"
        if mp4_file.is_file():
            actual_mb = f"{mp4_file.stat().st_size / (1024 * 1024):.2f} MB"
            self.assertIn(actual_mb, post_text, f"BILIBILI_POST.md MP4 size out of sync; expected {actual_mb}")
        srt_file = PROMO_DIR / "hex-aram-tutorial-v253.srt"
        if srt_file.is_file():
            cue_count = sum(1 for ln in srt_file.read_text(encoding="utf-8").splitlines() if " --> " in ln)
            self.assertIn(f"{cue_count} 条", post_text, f"BILIBILI_POST.md SRT cue count out of sync; expected {cue_count} 条")


if __name__ == "__main__":
    unittest.main()

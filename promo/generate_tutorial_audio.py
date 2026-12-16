#!/usr/bin/env python3
"""
Generate synced neural Chinese voiceover (edge-tts zh-CN-YunxiNeural),
copyright-free 120 BPM warm synth-chill BGM + scene SFX,
sidechain-ducked mix normalized to -16 LUFS, plus exact sentence-synced
timeline.json & .srt subtitles for the v2.5.3 Desktop EXE + Web Ranch Tutorial Video.

Enforces an automated ZERO-SENSITIVE-WORD & ZERO-REAL-IGN compliance gate before audio generation.
Separates phonetic `tts` text (e.g., "二一二", "H D 点 T H E W Z Y 点 com", "一对一") from clean
display `caption` text ("212", "hd.thewzy.com", "1v1") for natural audio and crisp synced subtitles.
Demo uses 5 virtual streamer aliases: 炫神 / 石页 / 迷离之道 / 冰块哥 / 酱油瓶.
"""

from __future__ import annotations

import asyncio
import json
import math
import re
import subprocess
from pathlib import Path

import edge_tts
import numpy as np
from scipy.io import wavfile
from scipy.signal import butter, filtfilt

PROMO_DIR = Path(__file__).resolve().parent
AUDIO_DIR = PROMO_DIR / "tutorial_audio"
SRT_PATH = PROMO_DIR / "hex-aram-tutorial-v253.srt"
VOICE = "zh-CN-YunxiNeural"
RATE = "+15%"
SR = 48000
SEG_GAP_SEC = 0.13

# Strict Bilibili content compliance & real-IGN privacy blocklist
FORBIDDEN_PATTERNS = [
    r"赌", r"博[彩弈]", r"菠菜", r"赔率", r"买马", r"外围", r"庄家", r"闲家", r"庄闲", r"押注", r"下注", r"底注", r"基准注",
    r"筹码", r"盘口", r"牛牛", r"炸金花", r"豹子", r"神龙炸弹", r"斗牛", r"同花顺", r"扑克",
    r"人民币", r"现金", r"资金", r"钱", r"\d+\s*元", r"[一二两三四五六七八九十百千万]元", r"元宝", r"\d+\s*块", r"[一二两三四五六七八九十百千万]块",
    r"转账", r"收款", r"付款", r"支付", r"支付宝", r"微信",
    r"红包", r"发包", r"拆包", r"拼手气", r"手气王", r"挂包", r"围剿包", r"合包", r"罚款", r"罚金", r"罚则", r"赏金", r"高额桌",
    r"账本", r"记账", r"算账", r"总账", r"结账", r"封账", r"入账", r"账单", r"结清", r"盈亏", r"净额", r"余额", r"金额", r"主盘", r"副盘",
    r"抽水", r"返现", r"佣金", r"提现", r"充值", r"外挂", r"注入", r"内存", r"作弊", r"封号", r"改游戏", r"修改游戏", r"脚本",
    r"RMB", r"CNY", r"¥", r"￥",
    r"给最高组发", r"给高的组发", r"官方本地接口", r"官方结算接口", r"官方只读接口", r"只读官方接口",
    # Real player IGNs must NEVER appear in tutorial narration, subtitles, cover, or video frames (unicode-escaped)
    "\u65e0\u5173\u98ce\u6708", "\u6298\u6728\u590f\u51ea", "\u590f\u590f\u590f\u590f\u590f\u5c0f\u8776", "\u590f\u5c0f\u8776", "\u0045lectronicsS", "\u843d\u6c34\u4e0d\u53ca\u6211\u610f\u6df1",
    "#86762", "#16538", "#38147", "#58516", "#54476",
]


def assert_compliant(label: str, text: str) -> None:
    for pat in FORBIDDEN_PATTERNS:
        m = re.search(pat, text, flags=re.IGNORECASE)
        if m:
            raise ValueError(
                f"[COMPLIANCE VIOLATION] {label} matched forbidden pattern {pat!r}: {m.group(0)!r} in {text!r}"
            )


SCENES = [
    {
        "id": "intro",
        "lead_in": 0.18,
        "tail_pad": 0.24,
        "sfx": "drop",
        "segments": [
            {
                "tts": "海克斯大乱斗开黑，还在手动算伤害、手排二一二吗？",
                "caption": "海克斯大乱斗开黑，还在手动算伤害、手排 212 吗？",
            },
            {
                "tts": "今天分享开源免费的桌面端和网页端双端联动助手：",
                "caption": "今天分享开源免费的「桌面端 + 网页端」双端联动助手",
            },
            {
                "tts": "免安装双击即用、严格本地只读接口、纯虚拟趣味统计。",
                "caption": "免安装双击即用 · 严格本地只读接口 · 纯虚拟趣味统计",
            },
            {
                "tts": "下面用炫神、石页、迷离之道、冰块哥和酱油瓶五位虚拟主播实测，从零带你把全部功能用明白！",
                "caption": "五位虚拟主播实测（炫神 / 石页 / 迷离之道 / 冰块哥 / 酱油瓶），从零带你用明白！",
            },
        ],
    },
    {
        "id": "start_lobby",
        "lead_in": 0.14,
        "tail_pad": 0.24,
        "sfx": "whoosh",
        "segments": [
            {
                "tts": "先看 Windows 桌面端怎么上手：下载单文件双击启动，首次确认使用须知即可进入主界面。",
                "caption": "01 桌面端上手：下载单文件双击启动，首次确认使用须知即可进入主界面",
            },
            {
                "tts": "开着客户端进大厅，房间进几个人就实时检测到几个，零手填名单：",
                "caption": "开着客户端进大厅，实时检测房间人数，零手填名单：",
            },
            {
                "tts": "一人单排自动开启防污染隔离门禁，三人自动切换各自为战，",
                "caption": "1 人单排自动开启防污染门禁 · 3 人自动切换「各自为战」",
            },
            {
                "tts": "五人满编后自动切回二一二模式，直接进入开黑就绪状态。",
                "caption": "5 人满编自动切回「212」模式，直接进入开黑就绪状态",
            },
        ],
    },
    {
        "id": "auto212_modes",
        "lead_in": 0.14,
        "tail_pad": 0.24,
        "sfx": "impact",
        "segments": [
            {
                "tts": "进选人或对局后，哪怕局中才打开助手，也能全场景自举补全五人名单，",
                "caption": "02 进对局自动识别：哪怕局中才打开助手，也能自举补全 5 人名单",
            },
            {
                "tts": "自动锁定一到五楼，按一二楼 A 组、三楼单人双倍 B 组、四五楼 C 组排好二一二。",
                "caption": "自动锁定 1F-5F：A组(1-2楼) / B组(3楼单人×2) / C组(4-5楼) 排好 212",
            },
            {
                "tts": "顶部随时一键切换二一二、二加二、各自为战或十人自定义，",
                "caption": "顶部一键切换：212 / 2+2 / 各自为战 / 十人自定义",
            },
            {
                "tts": "点玩家旁的小铅笔，还能自定义主播或好友备注名，换小号也能本机共享。",
                "caption": "点小铅笔可自定义主播/好友备注名，换小号本机共享",
            },
        ],
    },
    {
        "id": "hooks_vote",
        "lead_in": 0.14,
        "tail_pad": 0.24,
        "sfx": "chime",
        "segments": [
            {
                "tts": "主局之外想加一对一单挑？点「把挂单挑」或玩家行末的挂字，",
                "caption": "03 把挂与投票：主局外想加 1v1 单挑，点「把挂/单挑」或行末「挂」字",
            },
            {
                "tts": "可设跨局累计的持续把挂，或只算下一局的单局单挑，支持任意几比几伤害比。",
                "caption": "支持跨局累计「持续把挂」与只算下局「单局单挑」，任意几比几透明列式",
            },
            {
                "tts": "想调整个人系数，点「调整系数」发起投票：",
                "caption": "想调个人系数？点「调系数」发起 1.00× ~ 5.00× 精确系数投票",
            },
            {
                "tts": "房主自动赞成、非房主当事人自动回避，严格超过三分之二赞成才会生效。",
                "caption": "房主自动赞成 · 非房主当事人回避 · 严格 >2/3 赞成票生效",
            },
        ],
    },
    {
        "id": "demo_r1",
        "lead_in": 0.14,
        "tail_pad": 0.24,
        "sfx": "impact",
        "segments": [
            {
                "tts": "赛后助手秒抓精准对英雄伤害，并自动跳到结算页。",
                "caption": "04 第 1 局实测：赛后秒抓精准对英雄伤害，自动跳到「结算」页",
            },
            {
                "tts": "第一局四楼炫神六万六千四百原始伤害最高，但三楼石页单人双倍反超胜出，",
                "caption": "4F 炫神原始 66,417 最高，但 3F 石页 66,351×2 = 132,702 反超胜出",
            },
            {
                "tts": "同刻度双层横条一眼对比原始伤害与计分占比；",
                "caption": "同刻度双层占比条：一眼对比原始伤害占比与最终计分占比",
            },
            {
                "tts": "一楼迷离之道选出的三禁海克斯「小丑学院」也会自动高亮提醒，底部自动按牧场鸡数记分。",
                "caption": "自动高亮三禁海克斯「小丑学院」，底部自动按牧场鸡数记分",
            },
        ],
    },
    {
        "id": "demo_r2",
        "lead_in": 0.14,
        "tail_pad": 0.24,
        "sfx": "whoosh",
        "segments": [
            {
                "tts": "连打多局自动累记不漏局，第二局一楼迷离之道十一万九千七百伤害领跑胜出。",
                "caption": "05 多局回看：第 2 局 1F 迷离之道 119,749 领跑胜出",
            },
            {
                "tts": "点顶部切局器随时回看每一局明细，也支持左右方向键翻局，",
                "caption": "点顶部切局器随时回看多局明细（支持 ← / → 方向键翻局）",
            },
            {
                "tts": "还能原地切换模式重算、补挂单挑，或点路人按钮一键排除与恢复路人，三分钟重开局自动剔除。",
                "caption": "支持原地切模式重算、一键排除/恢复路人，3 分钟重开局自动剔除",
            },
        ],
    },
    {
        "id": "desktop_ledger",
        "lead_in": 0.14,
        "tail_pad": 0.24,
        "sfx": "impact",
        "segments": [
            {
                "tts": "切到总榜页，今晚三局战绩与算分已经自动汇总完成。",
                "caption": "06 桌面端总榜：今晚 3 局战绩与算分自动汇总",
            },
            {
                "tts": "点「算分规则」一键切换分、鸡、羊、牛牧场单位，",
                "caption": "点「算分规则」一键切换「分 / 鸡 / 羊 / 牛」牧场单位",
            },
            {
                "tts": "内置精确动态规划算出全局最少步数清分，两步清分零误差，",
                "caption": "内置 Exact Bitmask DP 算法，两步全局最少步数清分零误差",
            },
            {
                "tts": "一键复制清分清单发群，散场点「结束今晚」即可按日期归档。",
                "caption": "一键复制清分清单发群，点「结束今晚 · 存档」按日期归档",
            },
        ],
    },
    {
        "id": "recent_accounts",
        "lead_in": 0.14,
        "tail_pad": 0.24,
        "sfx": "shimmer",
        "segments": [
            {
                "tts": "开局前忘了开助手？点「导入近期战绩」，自动读取近四十局大乱斗，",
                "caption": "07 智能补导与多号隔离：点「导入近期战绩」自动读取近 40 局大乱斗",
            },
            {
                "tts": "按时间间隔与同玩车友拆成清晰的一桌桌，一键整桌补导绝不串桌。",
                "caption": "按时间与同玩车友智能拆分成桌，一键导入整桌绝不串桌",
            },
            {
                "tts": "换号登录按账号强隔离存档，关掉游戏客户端也能进只读离线清分视图安心核对。",
                "caption": "按账号 PUUID 强隔离存档 · 关客户端自动进入只读离线清分视图",
            },
        ],
    },
    {
        "id": "hud_theme_update",
        "lead_in": 0.14,
        "tail_pad": 0.24,
        "sfx": "chime",
        "segments": [
            {
                "tts": "点右上角「管理」抽屉，可开启置顶无边框 H U D 悬浮窗，",
                "caption": "08 HUD / 双主题 / 热更新：管理抽屉可开启置顶无边框 HUD 悬浮窗",
            },
            {
                "tts": "游戏视频设成「无边框」就能在角落实时看一到五楼、战绩和经济，赛后秒出精准伤害；",
                "caption": "游戏设为「无边框窗口」即可角落实时看 1F-5F / KDA / 经济，赛后秒出伤害",
            },
            {
                "tts": "顶栏一键切换暗色和暖羊皮纸浅色双主题，",
                "caption": "右上角一键切换「暖炭灰暗色 / 暖羊皮纸浅色」双主题",
            },
            {
                "tts": "抽屉内支持绑定云端房号，并内置安全校验一键自动热更新。",
                "caption": "支持绑定云端房号，内置 SHA-256 校验一键自动热更新",
            },
        ],
    },
    {
        "id": "web_sync",
        "lead_in": 0.14,
        "tail_pad": 0.24,
        "sfx": "shimmer",
        "segments": [
            {
                "tts": "想让队友手机电脑一起同步看分，打开网页端 H D 点 T H E W Z Y 点 com，",
                "caption": "09 网页端联机：打开 https://hd.thewzy.com（手机/电脑免安装）",
            },
            {
                "tts": "选「二一二牧场伤害桌」等模板点一键开桌，",
                "caption": "选「212 牧场伤害桌」等预设模板，点击「一键开桌并生成邀请链接」",
            },
            {
                "tts": "立刻生成六位房号和协作观战双二维码，队友扫码免安装同看。",
                "caption": "自动生成 6 位房号 + 协作/观战双二维码，队友扫码实时同看",
            },
            {
                "tts": "把房号填进桌面端管理抽屉，五人昵称、一到五楼和二一二分组零点击同步上桌！",
                "caption": "房号填入桌面端，5 人昵称、1F-5F 楼层与 212 分组零点击同步上桌！",
            },
        ],
    },
    {
        "id": "web_ranch",
        "lead_in": 0.14,
        "tail_pad": 0.24,
        "sfx": "impact",
        "segments": [
            {
                "tts": "赛后网页端自动弹出核对窗口，一到五楼伤害和三楼单人双倍一键确认入表。",
                "caption": "10 网页端结算与玩法：赛后自动弹出核对窗口，1F-5F 伤害一键确认入表",
            },
            {
                "tts": "切到结算页自由切换鸡、羊、牛牧场视图，动态规划两步算出与桌面端同口径清分，",
                "caption": "自由切换鸡/羊/牛牧场视图，Bitmask DP 两步算出与桌面端同口径清分",
            },
            {
                "tts": "还支持中途提前清分和高清战报图导出；",
                "caption": "支持中途下桌「提前清分」、一键复制群战报与高清战报图导出",
            },
            {
                "tts": "设置里更内置了五位数伤害凑十、末三位数字比拼和趣味随机分池互动玩法！",
                "caption": "内置趣味数值玩法：5 位数伤害凑十 (21111) · 末三位比拼 · 随机分池",
            },
        ],
    },
    {
        "id": "outro",
        "lead_in": 0.14,
        "tail_pad": 0.72,
        "sfx": "resolve",
        "segments": [
            {
                "tts": "桌面助手 V 二点五点三 仅九点二五兆单文件免安装，本地只读、纯虚拟统计、M I T 免费开源。",
                "caption": "v2.5.3 仅 9.25 MB 免安装双击即用 · 本地只读 · 纯虚拟统计 · MIT 免费开源",
            },
            {
                "tts": "在线网页端、官网高速直连、GitHub 开源仓库与国内免梯加速镜像都在简介和置顶评论，",
                "caption": "官网直连 hd.thewzy.com / GitHub 开源仓库 / 国内加速镜像见简介与置顶",
            },
            {
                "tts": "觉得实用记得点赞投币收藏支持，祝大家海克斯大乱斗开黑愉快！",
                "caption": "觉得实用记得点赞 + 投币 + 收藏支持，祝大家开黑愉快！",
            },
        ],
    },
]

# Populate combined `text` and `subtitle` fields for backwards compatibility with compliance tests
for _sc in SCENES:
    _sc["text"] = "".join(seg["tts"] for seg in _sc["segments"])
    _sc["subtitle"] = " · ".join(seg["caption"] for seg in _sc["segments"])


async def synth_voice_clips() -> None:
    AUDIO_DIR.mkdir(parents=True, exist_ok=True)
    cache_path = AUDIO_DIR / "tts_cache.json"
    cache: dict[str, str] = json.loads(cache_path.read_text(encoding="utf-8")) if cache_path.is_file() else {}
    keep_names: set[str] = set()

    for s_idx, sc in enumerate(SCENES):
        for seg_idx, seg in enumerate(sc["segments"]):
            stem = f"vo_{s_idx:02d}_{seg_idx:02d}_{sc['id']}"
            mp3_path = AUDIO_DIR / f"{stem}.mp3"
            wav_path = AUDIO_DIR / f"{stem}.wav"
            keep_names.add(mp3_path.name)
            keep_names.add(wav_path.name)
            sig_key = f"{VOICE}|{RATE}|{seg['tts']}"
            if cache.get(stem) == sig_key and mp3_path.is_file() and wav_path.is_file():
                continue
            comm = edge_tts.Communicate(seg["tts"], VOICE, rate=RATE)
            await comm.save(str(mp3_path))
            subprocess.run(
                [
                    "ffmpeg", "-y", "-i", str(mp3_path),
                    "-ar", str(SR), "-ac", "1", "-c:a", "pcm_s16le",
                    str(wav_path),
                ],
                check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
            )
            cache[stem] = sig_key

    for old in list(AUDIO_DIR.glob("vo_*.mp3")) + list(AUDIO_DIR.glob("vo_*.wav")):
        if old.name not in keep_names:
            old.unlink(missing_ok=True)
    cache_path.write_text(json.dumps(cache, ensure_ascii=False, indent=2), encoding="utf-8")


def read_mono_float(wav_path: Path) -> np.ndarray:
    sr, data = wavfile.read(str(wav_path))
    assert sr == SR, f"expected {SR}Hz got {sr}"
    if data.ndim > 1:
        data = data.mean(axis=1)
    sig = data.astype(np.float32) / 32768.0
    nz = np.where(np.abs(sig) > 0.012)[0]
    if len(nz) > 0:
        lead = int(0.030 * SR)
        tail = int(0.065 * SR)
        i0 = max(0, int(nz[0]) - lead)
        i1 = min(len(sig), int(nz[-1]) + tail)
        sig = sig[i0:i1].copy()
        fade = min(int(0.014 * SR), len(sig) // 4)
        if fade > 1:
            ramp = np.linspace(0.0, 1.0, fade, dtype=np.float32)
            sig[:fade] *= ramp
            sig[-fade:] *= ramp[::-1]
    return sig


def lowpass(sig: np.ndarray, cutoff_hz: float, order: int = 3) -> np.ndarray:
    nyq = 0.5 * SR
    b, a = butter(order, min(0.95, cutoff_hz / nyq), btype="low")
    return filtfilt(b, a, sig).astype(np.float32)


def synth_bgm(total_sec: float) -> np.ndarray:
    """Copyright-free 120 BPM warm studio groove tailored for clear tutorial voiceover."""
    n = int(math.ceil(total_sec * SR))
    t = np.arange(n, dtype=np.float32) / SR
    bpm = 120.0
    beat_sec = 60.0 / bpm
    bar_sec = beat_sec * 4.0

    chords = [
        [220.00, 261.63, 329.63, 392.00],  # Am7
        [174.61, 220.00, 261.63, 329.63],  # Fmaj7
        [261.63, 329.63, 392.00, 493.88],  # Cmaj7
        [196.00, 246.94, 293.66, 392.00],  # G6
    ]
    bass_roots = [110.00, 87.31, 130.81, 98.00]
    arp_patterns = [
        [440.00, 523.25, 659.25, 783.99, 659.25, 523.25, 587.33, 659.25],
        [349.23, 440.00, 523.25, 659.25, 523.25, 440.00, 523.25, 659.25],
        [523.25, 659.25, 783.99, 987.77, 783.99, 659.25, 587.33, 523.25],
        [392.00, 493.88, 587.33, 783.99, 587.33, 493.88, 523.25, 587.33],
    ]

    left = np.zeros(n, dtype=np.float32)
    right = np.zeros(n, dtype=np.float32)

    num_bars = int(math.ceil(total_sec / bar_sec)) + 1
    for bar in range(num_bars):
        i0 = int(bar * bar_sec * SR)
        i1 = min(n, int((bar + 1) * bar_sec * SR))
        if i0 >= n:
            break
        lt = np.arange(i1 - i0, dtype=np.float32) / SR
        ci = bar % len(chords)

        env = np.minimum(1.0, lt / 0.14) * np.minimum(1.0, np.maximum(0.0, (bar_sec - lt) / 0.18))
        beat_phase = (lt % beat_sec) / beat_sec
        pump = 0.58 + 0.42 * np.minimum(1.0, beat_phase / 0.35)

        pad_l = np.zeros_like(lt)
        pad_r = np.zeros_like(lt)
        for k, freq in enumerate(chords[ci]):
            detune = 1.0 + (0.0022 if k % 2 == 0 else -0.0022)
            pad_l += np.sin(2 * np.pi * freq * lt) * 0.15 + np.sin(2 * np.pi * freq * 2.0 * lt) * 0.025
            pad_r += np.sin(2 * np.pi * freq * detune * lt + 0.3) * 0.15 + np.sin(2 * np.pi * freq * 2.0 * lt) * 0.025

        bf = bass_roots[ci]
        bass = (np.sin(2 * np.pi * bf * lt) * 0.22 + np.sin(2 * np.pi * bf * 2.0 * lt) * 0.06) * pump * env

        left[i0:i1] += pad_l * env * pump * 0.55 + bass
        right[i0:i1] += pad_r * env * pump * 0.55 + bass

        eighth = beat_sec / 2.0
        for step in range(8):
            s0 = i0 + int(step * eighth * SR)
            s1 = min(n, s0 + int(eighth * 1.45 * SR))
            if s0 >= n:
                break
            st = np.arange(s1 - s0, dtype=np.float32) / SR
            af = arp_patterns[ci][step]
            pluck_env = np.exp(-st * 11.5) * np.minimum(1.0, st / 0.005)
            sig = (np.sin(2 * np.pi * af * st) + 0.28 * np.sin(2 * np.pi * af * 2.0 * st)) * pluck_env * 0.075
            pan = 0.36 if step % 2 == 0 else 0.64
            left[s0:s1] += sig * (1.0 - pan)
            right[s0:s1] += sig * pan

    rng = np.random.default_rng(2530)
    num_beats = int(math.ceil(total_sec / beat_sec))
    for b in range(num_beats):
        b0 = int(b * beat_sec * SR)
        if b % 2 == 0:
            k_len = min(n - b0, int(0.15 * SR))
            if k_len > 0:
                kt = np.arange(k_len, dtype=np.float32) / SR
                freq_sweep = 48.0 + 90.0 * np.exp(-kt * 32.0)
                phase = 2.0 * np.pi * np.cumsum(freq_sweep) / SR
                kick = np.sin(phase) * np.exp(-kt * 16.0) * 0.22
                left[b0 : b0 + k_len] += kick
                right[b0 : b0 + k_len] += kick
        if b % 2 == 1:
            sn_len = min(n - b0, int(0.10 * SR))
            if sn_len > 0:
                st = np.arange(sn_len, dtype=np.float32) / SR
                noise = rng.standard_normal(sn_len).astype(np.float32)
                snare = (noise * 0.7 + np.sin(2 * np.pi * 195.0 * st) * 0.3) * np.exp(-st * 28.0) * 0.09
                left[b0 : b0 + sn_len] += snare
                right[b0 : b0 + sn_len] += snare
        h0 = int((b + 0.5) * beat_sec * SR)
        h_len = min(n - h0, int(0.042 * SR))
        if h_len > 0 and h0 < n:
            ht = np.arange(h_len, dtype=np.float32) / SR
            hh = rng.standard_normal(h_len).astype(np.float32) * np.exp(-ht * 65.0) * 0.038
            left[h0 : h0 + h_len] += hh * 0.85
            right[h0 : h0 + h_len] += hh * 1.15

    left = lowpass(left, 6400.0, order=2)
    right = lowpass(right, 6400.0, order=2)

    fade_in = np.minimum(1.0, t / 0.6)
    fade_out = np.minimum(1.0, np.maximum(0.0, (total_sec - t) / 1.5))
    env_master = fade_in * fade_out
    stereo = np.stack([left * env_master, right * env_master], axis=1)
    peak = float(np.max(np.abs(stereo))) + 1e-6
    return (stereo / peak) * 0.62


def add_sfx(mix: np.ndarray, start_sec: float, kind: str) -> None:
    n = mix.shape[0]
    i0 = max(0, int(start_sec * SR))
    rng = np.random.default_rng(abs(hash((kind, int(start_sec * 100)))) % (2**31))

    if kind == "drop":
        dur = 0.52
        ln = min(n - i0, int(dur * SR))
        if ln <= 0:
            return
        t = np.arange(ln, dtype=np.float32) / SR
        f = 130.0 * np.exp(-t * 4.5) + 46.0
        sig = np.sin(2 * np.pi * np.cumsum(f) / SR) * np.exp(-t * 4.2) * 0.22
        chime = np.sin(2 * np.pi * 659.25 * t) * np.exp(-t * 8.0) * 0.08
        mix[i0 : i0 + ln, 0] += sig + chime
        mix[i0 : i0 + ln, 1] += sig + chime
    elif kind == "whoosh":
        dur = 0.32
        ln = min(n - i0, int(dur * SR))
        if ln <= 0:
            return
        t = np.arange(ln, dtype=np.float32) / SR
        noise = lowpass(rng.standard_normal(ln).astype(np.float32), 1800.0, order=2)
        env = np.sin(np.pi * t / dur) ** 1.6
        sig = noise * env * 0.13
        mix[i0 : i0 + ln, 0] += sig * 0.85
        mix[i0 : i0 + ln, 1] += sig * 1.15
    elif kind == "shimmer":
        dur = 0.50
        ln = min(n - i0, int(dur * SR))
        if ln <= 0:
            return
        t = np.arange(ln, dtype=np.float32) / SR
        env = np.exp(-t * 5.2) * np.minimum(1.0, t / 0.02)
        mix[i0 : i0 + ln, 0] += (np.sin(2 * np.pi * 880.0 * t) + 0.55 * np.sin(2 * np.pi * 1318.5 * t)) * env * 0.07
        mix[i0 : i0 + ln, 1] += (np.sin(2 * np.pi * 1046.5 * t) + 0.55 * np.sin(2 * np.pi * 1568.0 * t)) * env * 0.07
    elif kind == "chime":
        dur = 0.40
        ln = min(n - i0, int(dur * SR))
        if ln <= 0:
            return
        t = np.arange(ln, dtype=np.float32) / SR
        env = np.exp(-t * 8.5) * np.minimum(1.0, t / 0.008)
        sig = (np.sin(2 * np.pi * 783.99 * t) + 0.5 * np.sin(2 * np.pi * 1174.66 * t)) * env * 0.09
        mix[i0 : i0 + ln, 0] += sig
        mix[i0 : i0 + ln, 1] += sig
    elif kind == "impact":
        dur = 0.60
        ln = min(n - i0, int(dur * SR))
        if ln <= 0:
            return
        t = np.arange(ln, dtype=np.float32) / SR
        boom = np.sin(2 * np.pi * (92.0 * np.exp(-t * 8.0) + 48.0) * t) * np.exp(-t * 5.0) * 0.20
        chord = (np.sin(2 * np.pi * 523.25 * t) + np.sin(2 * np.pi * 659.25 * t) + np.sin(2 * np.pi * 783.99 * t)) * np.exp(-t * 4.5) * 0.05
        mix[i0 : i0 + ln, 0] += boom + chord
        mix[i0 : i0 + ln, 1] += boom + chord
    elif kind == "resolve":
        dur = 1.05
        ln = min(n - i0, int(dur * SR))
        if ln <= 0:
            return
        t = np.arange(ln, dtype=np.float32) / SR
        env = np.exp(-t * 2.6) * np.minimum(1.0, t / 0.03)
        chord = (
            np.sin(2 * np.pi * 440.0 * t)
            + np.sin(2 * np.pi * 523.25 * t)
            + np.sin(2 * np.pi * 659.25 * t)
            + 0.7 * np.sin(2 * np.pi * 880.0 * t)
        ) * env * 0.055
        mix[i0 : i0 + ln, 0] += chord
        mix[i0 : i0 + ln, 1] += chord


def format_srt_ts(sec: float) -> str:
    ms = int(round(max(0.0, sec) * 1000))
    h, rem = divmod(ms, 3600000)
    m, rem = divmod(rem, 60000)
    s, ms = divmod(rem, 1000)
    return f"{h:02d}:{m:02d}:{s:02d},{ms:03d}"


def main() -> None:
    print("[0/3] Running strict zero-sensitive-word & zero-real-IGN compliance gate...")
    seg_count = 0
    for sc in SCENES:
        assert_compliant(f"scene:{sc['id']}:text", sc["text"])
        assert_compliant(f"scene:{sc['id']}:subtitle", sc["subtitle"])
        for j, seg in enumerate(sc["segments"]):
            assert_compliant(f"scene:{sc['id']}:seg{j}:tts", seg["tts"])
            assert_compliant(f"scene:{sc['id']}:seg{j}:caption", seg["caption"])
            seg_count += 1
    print(f"      [PASS] 0 forbidden terms & 0 real IGNs across all {len(SCENES)} scenes ({seg_count} synced segments).")

    print(f"[1/3] Synthesizing {seg_count} sentence-level Chinese neural voiceover clips ({VOICE} @ {RATE})...")
    asyncio.run(synth_voice_clips())

    timeline = []
    srt_cues: list[dict] = []
    cursor = 0.0
    clips: list[tuple[float, np.ndarray]] = []

    for s_idx, sc in enumerate(SCENES):
        scene_start = cursor
        seg_cursor = scene_start + sc["lead_in"]
        vo_start = seg_cursor
        scene_segs = []

        for seg_idx, seg in enumerate(sc["segments"]):
            wav_path = AUDIO_DIR / f"vo_{s_idx:02d}_{seg_idx:02d}_{sc['id']}.wav"
            vo = read_mono_float(wav_path)
            vo_dur = len(vo) / SR

            st = seg_cursor
            en = st + vo_dur
            clips.append((st, vo))

            seg_rec = {
                "start": round(st, 3),
                "end": round(en, 3),
                "tts": seg["tts"],
                "caption": seg["caption"],
            }
            scene_segs.append(seg_rec)
            srt_cues.append(seg_rec)
            seg_cursor = en + (SEG_GAP_SEC if seg_idx + 1 < len(sc["segments"]) else 0.0)

        vo_end = scene_segs[-1]["end"]
        scene_end = vo_end + sc["tail_pad"]

        timeline.append(
            {
                "index": s_idx,
                "id": sc["id"],
                "start": round(scene_start, 3),
                "vo_start": round(vo_start, 3),
                "vo_end": round(vo_end, 3),
                "end": round(scene_end, 3),
                "duration": round(scene_end - scene_start, 3),
                "text": sc["text"],
                "subtitle": sc["subtitle"],
                "segments": scene_segs,
                "sfx": sc["sfx"],
            }
        )
        cursor = scene_end

    total_sec = round(cursor, 3)
    print(f"[2/3] Mixing {len(clips)} voice segments + 120 BPM warm BGM + SFX ({total_sec:.2f}s)...")

    bgm = synth_bgm(total_sec)
    n = bgm.shape[0]
    voice_track = np.zeros(n, dtype=np.float32)

    for st, vo in clips:
        i0 = int(st * SR)
        i1 = min(n, i0 + len(vo))
        voice_track[i0:i1] += vo[: i1 - i0]

    vo_activity = (np.abs(voice_track) > 0.015).astype(np.float32)
    win = int(0.28 * SR)
    kernel = np.ones(win, dtype=np.float32) / win
    smooth_act = np.convolve(vo_activity, kernel, mode="same")
    duck = np.clip(1.0 - smooth_act * 1.85, 0.18, 1.0).astype(np.float32)

    mix = np.zeros((n, 2), dtype=np.float32)
    mix[:, 0] = bgm[:, 0] * duck * 0.25 + voice_track * 0.95
    mix[:, 1] = bgm[:, 1] * duck * 0.25 + voice_track * 0.95

    for item in timeline:
        add_sfx(mix, item["start"] + 0.04, item["sfx"])

    mix = np.tanh(mix * 1.10) / 1.10

    raw_mix_wav = AUDIO_DIR / "raw_mix.wav"
    master_wav = AUDIO_DIR / "master_mix.wav"
    wavfile.write(str(raw_mix_wav), SR, np.clip(mix * 32767.0, -32768, 32767).astype(np.int16))

    print("[3/3] Loudness-normalizing master mix to -16 LUFS...")
    subprocess.run(
        [
            "ffmpeg", "-y", "-i", str(raw_mix_wav),
            "-af", "loudnorm=I=-16:TP=-1.5:LRA=9",
            "-ar", str(SR), "-ac", "2", "-c:a", "pcm_s16le",
            str(master_wav),
        ],
        check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
    )

    (AUDIO_DIR / "timeline.json").write_text(
        json.dumps({"total_sec": total_sec, "scenes": timeline}, ensure_ascii=False, indent=2),
        encoding="utf-8",
    )

    srt_lines = []
    for i, cue in enumerate(srt_cues, start=1):
        srt_lines.append(
            f"{i}\n{format_srt_ts(cue['start'])} --> {format_srt_ts(cue['end'])}\n{cue['caption']}\n"
        )
    SRT_PATH.write_text("\n".join(srt_lines), encoding="utf-8", newline="\n")

    print(f"[OK] Generated {master_wav} ({total_sec:.2f}s, -16 LUFS) & {SRT_PATH} ({len(srt_cues)} synced cues)")
    for item in timeline:
        mm, ss = divmod(int(round(item["start"])), 60)
        print(f"     Scene {item['index']:02d} [{item['id']:16s}] {mm:02d}:{ss:02d} ({item['start']:6.2f}s - {item['end']:6.2f}s, {item['duration']:.2f}s, {len(item['segments'])} cues)")


if __name__ == "__main__":
    main()

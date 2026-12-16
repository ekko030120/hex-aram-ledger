#!/usr/bin/env python3
"""
Render the polished 1080p 30fps v2.5.3 Bilibili Tutorial Video
(promo/hex-aram-tutorial-v253.mp4) and high-CTR Cover (promo/bilibili-cover-v253.png + promo/bilibili-cover.png).

Showcases Desktop EXE v2.5.3 + Web (https://hd.thewzy.com) end-to-end with
5 virtual streamer aliases (炫神 / 石页 / 迷离之道 / 冰块哥 / 酱油瓶) over real Hex ARAM match data,
auto 1p/3p/5p lobby detection, auto 1F-5F ChampSelect floor & 212 grouping, and Ranch (鸡/羊/牛) settlement.

Enforces an automated ZERO-SENSITIVE-WORD & ZERO-REAL-IGN compliance check across every rendered string.
"""

from __future__ import annotations

import json
import math
import shutil
import subprocess
import sys
from pathlib import Path

import numpy as np
from PIL import Image, ImageDraw, ImageFilter, ImageFont

PROMO_DIR = Path(__file__).resolve().parent
PROJECT_ROOT = PROMO_DIR.parent
SHOTS_DIR = PROMO_DIR / "tutorial_shots"
AUDIO_DIR = PROMO_DIR / "tutorial_audio"
FAVICON_PATH = PROJECT_ROOT / "assistant" / "internal" / "ui" / "favicon.png"
OUT_MP4 = PROMO_DIR / "hex-aram-tutorial-v253.mp4"
OUT_COVER = PROMO_DIR / "bilibili-cover-v253.png"
README_COVER = PROMO_DIR / "bilibili-cover.png"

sys.path.insert(0, str(PROMO_DIR))
from generate_tutorial_audio import assert_compliant

W, H = 1920, 1080
FPS = 30

# Warm Charcoal, Terracotta, Emerald & Ranch Gold Palette
C_BG = (24, 24, 22)
C_TEXT = (246, 244, 238)
C_TEXT_SEC = (196, 192, 182)
C_ACCENT = (217, 119, 87)
C_ACCENT_BRIGHT = (240, 150, 118)
C_OK = (91, 185, 140)
C_OK_BRIGHT = (138, 224, 180)
C_GOLD = (229, 185, 92)
C_GOLD_BRIGHT = (245, 222, 170)

FONT_BOLD = r"C:\Windows\Fonts\msyhbd.ttc"
FONT_REG = r"C:\Windows\Fonts\SourceHanSansSC-Medium.ttf"
if not Path(FONT_REG).is_file():
    FONT_REG = r"C:\Windows\Fonts\msyh.ttc"


def load_font(size: int, bold: bool = True) -> ImageFont.FreeTypeFont:
    return ImageFont.truetype(FONT_BOLD if bold else FONT_REG, size)


F_HUGE = load_font(68, True)
F_HERO = load_font(54, True)
F_TITLE = load_font(38, True)
F_SUBTITLE = load_font(29, True)
F_CARD_TITLE = load_font(26, True)
F_BADGE = load_font(22, True)
F_BODY = load_font(21, False)
F_SMALL = load_font(19, False)
F_URL = load_font(23, True)
F_KPI = load_font(42, True)


def ease_out_cubic(x: float) -> float:
    x = max(0.0, min(1.0, x))
    return 1.0 - (1.0 - x) ** 3


def make_studio_base() -> Image.Image:
    yy, xx = np.mgrid[0:H, 0:W].astype(np.float32)
    nx = xx / W
    ny = yy / H

    r = np.full((H, W), 22.0, dtype=np.float32)
    g = np.full((H, W), 22.0, dtype=np.float32)
    b = np.full((H, W), 20.0, dtype=np.float32)

    d1 = ((nx - 0.85) / 0.54) ** 2 + ((ny - 0.14) / 0.52) ** 2
    g1 = np.exp(-d1 * 2.0)
    r += g1 * 54.0
    g += g1 * 24.0
    b += g1 * 14.0

    d2 = ((nx - 0.12) / 0.52) ** 2 + ((ny - 0.86) / 0.48) ** 2
    g2 = np.exp(-d2 * 2.1)
    r += g2 * 14.0
    g += g2 * 32.0
    b += g2 * 24.0

    dv = ((nx - 0.5) * 1.44) ** 2 + ((ny - 0.5) * 1.44) ** 2
    vig = np.clip(1.0 - dv * 0.30, 0.64, 1.0)
    rgb = np.stack([r * vig, g * vig, b * vig], axis=2)
    img = Image.fromarray(np.clip(rgb, 0, 255).astype(np.uint8), mode="RGB").convert("RGBA")

    grid = Image.new("RGBA", (W, H), (0, 0, 0, 0))
    draw = ImageDraw.Draw(grid)
    rad = 52
    dx = rad * 1.5
    dy = rad * math.sqrt(3)
    for col in range(-1, int(W / dx) + 2):
        for row in range(-1, int(H / dy) + 2):
            cx = col * dx
            cy = row * dy + (dy / 2 if col % 2 else 0)
            pts = [
                (cx + rad * math.cos(math.radians(60 * k)), cy + rad * math.sin(math.radians(60 * k)))
                for k in range(6)
            ]
            draw.polygon(pts, outline=(255, 245, 230, 9))
    return Image.alpha_composite(img, grid)


def make_framed_window(
    shot_path: Path,
    target_w: int,
    radius: int = 20,
    border_rgba: tuple[int, int, int, int] = (217, 119, 87, 150),
    shadow_pad: int = 34,
) -> tuple[Image.Image, tuple[int, int]]:
    src = Image.open(shot_path).convert("RGBA")
    target_h = int(round(target_w * src.height / src.width))
    resized = src.resize((target_w, target_h), Image.Resampling.LANCZOS)

    mask = Image.new("L", (target_w, target_h), 0)
    ImageDraw.Draw(mask).rounded_rectangle([0, 0, target_w - 1, target_h - 1], radius=radius, fill=255)
    rounded = Image.new("RGBA", (target_w, target_h), (0, 0, 0, 0))
    rounded.paste(resized, (0, 0), mask)

    cw = target_w + shadow_pad * 2
    ch = target_h + shadow_pad * 2
    canvas = Image.new("RGBA", (cw, ch), (0, 0, 0, 0))

    sh = Image.new("RGBA", (cw, ch), (0, 0, 0, 0))
    ImageDraw.Draw(sh).rounded_rectangle(
        [shadow_pad, shadow_pad + 10, shadow_pad + target_w, shadow_pad + target_h + 10],
        radius=radius, fill=(0, 0, 0, 165),
    )
    sh = sh.filter(ImageFilter.GaussianBlur(18))
    canvas = Image.alpha_composite(canvas, sh)

    glow = Image.new("RGBA", (cw, ch), (0, 0, 0, 0))
    ImageDraw.Draw(glow).rounded_rectangle(
        [shadow_pad - 2, shadow_pad - 2, shadow_pad + target_w + 2, shadow_pad + target_h + 2],
        radius=radius + 2, outline=(border_rgba[0], border_rgba[1], border_rgba[2], 65), width=5,
    )
    glow = glow.filter(ImageFilter.GaussianBlur(8))
    canvas = Image.alpha_composite(canvas, glow)

    canvas.paste(rounded, (shadow_pad, shadow_pad), rounded)

    bd = Image.new("RGBA", (cw, ch), (0, 0, 0, 0))
    ImageDraw.Draw(bd).rounded_rectangle(
        [shadow_pad, shadow_pad, shadow_pad + target_w - 1, shadow_pad + target_h - 1],
        radius=radius, outline=border_rgba, width=2,
    )
    canvas = Image.alpha_composite(canvas, bd)
    return canvas, (target_w, target_h)


def blit(dst: Image.Image, src: Image.Image, x: int, y: int) -> None:
    if src.mode != "RGBA":
        dst.paste(src, (x, y))
    else:
        dst.paste(src, (x, y), src)


def draw_centered_text(
    draw: ImageDraw.ImageDraw, center_x: int, y: int, text: str,
    font: ImageFont.FreeTypeFont, fill: tuple[int, ...],
) -> tuple[int, int]:
    bbox = draw.textbbox((0, 0), text, font=font)
    tw, th = bbox[2] - bbox[0], bbox[3] - bbox[1]
    draw.text((center_x - tw // 2 - bbox[0], y - bbox[1]), text, font=font, fill=fill)
    return tw, th


def draw_pill(
    canvas: Image.Image, x: int, y: int, text: str, font: ImageFont.FreeTypeFont,
    bg: tuple[int, int, int, int], fg: tuple[int, int, int, int],
    border: tuple[int, int, int, int] | None = None,
    pad_x: int = 20, pad_y: int = 9, centered: bool = False,
) -> tuple[int, int]:
    tmp = ImageDraw.Draw(canvas)
    bbox = tmp.textbbox((0, 0), text, font=font)
    tw, th = bbox[2] - bbox[0], bbox[3] - bbox[1]
    pw, ph = tw + pad_x * 2, th + pad_y * 2
    x0 = x - pw // 2 if centered else x
    ov = Image.new("RGBA", (pw + 4, ph + 4), (0, 0, 0, 0))
    od = ImageDraw.Draw(ov)
    od.rounded_rectangle(
        [1, 1, pw + 1, ph + 1], radius=ph // 2, fill=bg,
        outline=border, width=2 if border else 0,
    )
    od.text((pad_x + 1 - bbox[0], pad_y + 1 - bbox[1]), text, font=font, fill=fg)
    blit(canvas, ov, x0 - 1, y - 1)
    return pw, ph


def draw_info_card(
    canvas: Image.Image, x: int, y: int, w: int, h: int,
    tag: str, title: str, lines: list[str], alpha: float,
    accent: tuple[int, int, int] = C_ACCENT,
    accent_bright: tuple[int, int, int] = C_ACCENT_BRIGHT,
) -> None:
    if alpha <= 0.02:
        return
    a = max(0.0, min(1.0, alpha))
    ov = Image.new("RGBA", (w + 4, h + 4), (0, 0, 0, 0))
    od = ImageDraw.Draw(ov)
    od.rounded_rectangle(
        [1, 1, w + 1, h + 1], radius=18,
        fill=(34, 34, 32, int(236 * a)),
        outline=(accent[0], accent[1], accent[2], int(165 * a)), width=2,
    )
    tb = od.textbbox((0, 0), tag, font=F_SMALL)
    tw = (tb[2] - tb[0]) + 22
    od.rounded_rectangle(
        [20, 18, 20 + tw, 46], radius=14,
        fill=(accent[0], accent[1], accent[2], int(46 * a)),
        outline=(accent[0], accent[1], accent[2], int(180 * a)), width=1,
    )
    od.text((31 - tb[0], 22 - tb[1]), tag, font=F_SMALL, fill=(*accent_bright, int(255 * a)))
    od.text((20, 56), title, font=F_CARD_TITLE, fill=(246, 244, 238, int(255 * a)))
    ly = 98
    for ln in lines:
        od.text((20, ly), ln, font=F_BODY, fill=(198, 194, 184, int(255 * a)))
        ly += 33
    blit(canvas, ov, x, y)


def draw_header_ribbon(
    canvas: Image.Image, step_tag: str, title: str, progress: float,
    accent: tuple[int, int, int] = C_ACCENT,
    accent_bright: tuple[int, int, int] = C_ACCENT_BRIGHT,
) -> None:
    p = ease_out_cubic(min(1.0, progress / 0.14))
    y_off = int((1.0 - p) * -20)
    alpha = int(255 * p)
    if alpha <= 4:
        return
    ov = Image.new("RGBA", (W, 108), (0, 0, 0, 0))
    od = ImageDraw.Draw(ov)

    b_tag = od.textbbox((0, 0), step_tag, font=F_BADGE)
    tag_w = (b_tag[2] - b_tag[0]) + 28
    tag_h = 38
    b_tit = od.textbbox((0, 0), title, font=F_TITLE)
    tit_w = b_tit[2] - b_tit[0]
    gap = 18
    x0 = (W - (tag_w + gap + tit_w)) // 2
    y_base = 30 + y_off

    od.rounded_rectangle(
        [x0, y_base + 5, x0 + tag_w, y_base + 5 + tag_h], radius=19,
        fill=(accent[0], accent[1], accent[2], int(46 * p)),
        outline=(accent[0], accent[1], accent[2], int(198 * p)), width=2,
    )
    od.text(
        (x0 + 14 - b_tag[0], y_base + 5 + (tag_h - (b_tag[3] - b_tag[1])) // 2 - b_tag[1]),
        step_tag, font=F_BADGE, fill=(*accent_bright, alpha),
    )
    od.text((x0 + tag_w + gap - b_tit[0], y_base + 2 - b_tit[1]), title, font=F_TITLE, fill=(246, 244, 238, alpha))
    blit(canvas, ov, 0, 0)


def draw_subtitle(canvas: Image.Image, text: str, alpha_f: float) -> None:
    if not text or alpha_f <= 0.02:
        return
    a = max(0.0, min(1.0, alpha_f))
    ov = Image.new("RGBA", (W, 98), (0, 0, 0, 0))
    od = ImageDraw.Draw(ov)
    bbox = od.textbbox((0, 0), text, font=F_SUBTITLE)
    tw, th = bbox[2] - bbox[0], bbox[3] - bbox[1]
    pad_x, pad_y = 32, 13
    pw, ph = tw + pad_x * 2, th + pad_y * 2
    x0, y0 = (W - pw) // 2, (98 - ph) // 2
    od.rounded_rectangle(
        [x0, y0, x0 + pw, y0 + ph], radius=ph // 2,
        fill=(18, 18, 16, int(226 * a)),
        outline=(217, 119, 87, int(140 * a)), width=2,
    )
    od.text((x0 + pad_x - bbox[0], y0 + pad_y - bbox[1]), text, font=F_SUBTITLE, fill=(248, 246, 240, int(255 * a)))
    blit(canvas, ov, 0, H - 104)


def draw_embers(canvas: Image.Image, t_sec: float, particles: list[tuple[float, float, float, float, int]]) -> None:
    od = ImageDraw.Draw(canvas, "RGBA")
    for x0, y0, speed, rad, kind in particles:
        y = (y0 - t_sec * speed) % (H + 60) - 30
        x = x0 + math.sin(t_sec * 0.85 + y0 * 0.01) * 16.0
        alpha = int(38 + 24 * math.sin(t_sec * 2.0 + x0 * 0.02))
        col = (217, 119, 87, alpha) if kind == 0 else (229, 185, 92, alpha // 2)
        od.ellipse([x - rad, y - rad, x + rad, y + rad], fill=col)


def draw_spotlight_box(
    canvas: Image.Image, rect: tuple[int, int, int, int], t_sec: float, alpha_f: float,
    color: tuple[int, int, int] = C_ACCENT, bright: tuple[int, int, int] = C_ACCENT_BRIGHT,
) -> None:
    if alpha_f <= 0.02:
        return
    pulse = 0.74 + 0.26 * math.sin(t_sec * 5.8)
    a = int(255 * alpha_f * pulse)
    od = ImageDraw.Draw(canvas, "RGBA")
    x0, y0, x1, y1 = rect
    od.rounded_rectangle([x0 - 4, y0 - 4, x1 + 4, y1 + 4], radius=16, outline=(*color, int(a * 0.35)), width=8)
    od.rounded_rectangle([x0, y0, x1, y1], radius=14, outline=(*bright, a), width=3)


def paste_scaled_centered(
    canvas: Image.Image, img: Image.Image, cx: int, cy: int, scale: float = 1.0,
) -> tuple[int, int, int, int]:
    if abs(scale - 1.0) > 0.002:
        cur = img.resize((max(2, int(round(img.width * scale))), max(2, int(round(img.height * scale)))), Image.Resampling.BILINEAR)
    else:
        cur = img
    x0, y0 = cx - cur.width // 2, cy - cur.height // 2
    blit(canvas, cur, x0, y0)
    return (x0, y0, x0 + cur.width, y0 + cur.height)


def build_cover(studio: Image.Image, emblem: Image.Image, shot_212: Image.Image, shot_lb: Image.Image) -> None:
    """Render 1920x1080 zero-sensitive-word & zero-real-IGN Bilibili tutorial cover."""
    cover_texts = [
        "海克斯大乱斗 · v2.5.3 MIT 开源免费",
        "212 自动认楼层",
        "牧场算分全教程",
        "桌面端 + 网页端联动 · 自动算伤害 · 鸡羊牛清分",
        "进对局自动识别 1F-5F 与 212 自动分组",
        "虚拟主播案例实测 · Bitmask DP 最少步数清分",
        "9.25 MB 免安装 · 本地只读接口 · 纯虚拟统计",
        "hd.thewzy.com   ·   github.com/ekko030120/hex-aram-ledger",
    ]
    for idx, t in enumerate(cover_texts):
        assert_compliant(f"cover:{idx}", t)

    cover = studio.copy()
    glow = Image.new("RGBA", (W, H), (0, 0, 0, 0))
    gd = ImageDraw.Draw(glow)
    gd.ellipse([900, 80, 1980, 1060], fill=(217, 119, 87, 38))
    gd.ellipse([1040, 20, 1920, 620], fill=(91, 185, 140, 26))
    glow = glow.filter(ImageFilter.GaussianBlur(85))
    cover = Image.alpha_composite(cover, glow)

    card_back = shot_212.resize((880, int(round(880 * shot_212.height / shot_212.width))), Image.Resampling.LANCZOS)
    card_front = shot_lb.resize((900, int(round(900 * shot_lb.height / shot_lb.width))), Image.Resampling.LANCZOS)
    cover.alpha_composite(card_back, (996, 36))
    cover.alpha_composite(card_front, (956, 382))

    scrim = Image.new("RGBA", (W, H), (0, 0, 0, 0))
    sd = ImageDraw.Draw(scrim)
    for x in range(0, 1080, 8):
        ratio = max(0.0, 1.0 - x / 1080.0)
        sd.rectangle([x, 0, x + 8, H], fill=(16, 16, 14, int(218 * (ratio ** 1.15))))
    cover = Image.alpha_composite(cover, scrim)

    lx = 80
    cover.alpha_composite(emblem.resize((58, 58), Image.Resampling.LANCZOS), (lx, 80))
    draw = ImageDraw.Draw(cover)
    draw.text((lx + 76, 90), cover_texts[0], font=load_font(28, True), fill=C_GOLD_BRIGHT)

    f1 = load_font(104, True)
    f2 = load_font(108, True)
    draw.text((lx + 4, 184), cover_texts[1], font=f1, fill=(0, 0, 0, 160))
    draw.text((lx, 180), cover_texts[1], font=f1, fill=C_TEXT)
    draw.text((lx + 4, 314), cover_texts[2], font=f2, fill=(0, 0, 0, 165))
    draw.text((lx, 310), cover_texts[2], font=f2, fill=C_ACCENT)

    draw.rounded_rectangle([lx, 464, lx + 175, 474], radius=5, fill=C_ACCENT)
    draw.rounded_rectangle([lx + 188, 464, lx + 305, 474], radius=5, fill=C_OK)

    draw.text((lx, 498), cover_texts[3], font=load_font(30, True), fill=C_TEXT_SEC)

    pill_y = 588
    pills = [
        (cover_texts[4], (91, 185, 140, 48), C_OK_BRIGHT, (91, 185, 140, 210)),
        (cover_texts[5], (217, 119, 87, 54), C_ACCENT_BRIGHT, (217, 119, 87, 215)),
        (cover_texts[6], (229, 185, 92, 44), C_GOLD_BRIGHT, (229, 185, 92, 200)),
    ]
    f_cp = load_font(27, True)
    for label, bg, fg, bd in pills:
        draw_pill(cover, lx, pill_y, label, f_cp, bg=bg, fg=(*fg, 255), border=bd, pad_x=24, pad_y=13)
        pill_y += 86

    draw.text((lx, 948), cover_texts[7], font=load_font(22, True), fill=(184, 180, 170, 255))
    cover.convert("RGB").save(OUT_COVER, format="PNG", optimize=True)
    shutil.copy2(OUT_COVER, README_COVER)
    print(f"[OK] Saved Bilibili 1920x1080 cover -> {OUT_COVER} & {README_COVER}")


def validate_all_onscreen_strings() -> None:
    """Assert 0 forbidden words & 0 real IGNs across EVERY hardcoded on-screen text string in the tutorial."""
    onscreen = [
        "海克斯大乱斗 · 桌面端 + 网页端完整教程",
        "v2.5.3 自动认 212 楼层 · 牧场算分与最少步数清分演示",
        "亮点 #1", "进对局自动识别 1F-5F 与 212",
        "选人阶段 / 途中启动全场景自动锁楼层", "1-2楼 A组 · 3楼 B组(×2) · 4-5楼 C组",
        "亮点 #2", "赛后自动牧场算分与全局最优清分",
        "自动抓取对英雄伤害，支持分/鸡/羊/牛", "桌面与网页同用 Bitmask DP 最少步数清分",
        "案例演示", "炫神 / 石页 / 迷离之道 / 冰块哥 / 酱油瓶",
        "全程本地只读接口 · 纯虚拟趣味统计", "桌面端 + 网页端 hd.thewzy.com 全打通",
        "01 / 房间检测", "大厅实时人数检测 · 1人 / 3人 / 5人自动适配",
        "当前 1 人：单排防污染自动开启", "当前 3 人：自动切换各自为战", "当前 5 人：自动切回 212 分组就绪",
        "02 / 自动212", "进对局自动识别 1F-5F 楼层 · 212 自动排组零手调",
        "1F-5F 楼层已锁定 · A组(1-2楼) / B组(3楼×2) / C组(4-5楼) 自动就位",
        "03 / 第1局演示", "第 1 局伤害实测 · 精准伤害结算 + 本局算分",
        "4F 炫神 (不落魔锋)", "原始对英雄伤害 66,417 · 全队最高", "同组 5F 酱油瓶 28,001 · C组总计 94,418",
        "3F 石页 (暗黑元首)", "原始 66,351 × 单人双倍 = 132,702 胜出", "同刻度双层横条：原始 25.3% → 最终 40.3%",
        "本局牧场自动算分", "C 组向 B 组记分 · 每人记 1 鸡", "散场统一在总榜自动汇总清分",
        "04 / 多局回看", "第 2 局实测 · 1F 迷离之道 119,749 伤害领跑",
        "切局器回看第 2 / 3 局", "1F 迷离之道 (无极剑圣) 29/14/22", "A 组总计 133,940 拿下第 2 局",
        "4F 炫神 (未来守护者) 57,889", "每局自动记录，随时切换原局重算", "自动识别 3 分钟重开局不计入总榜",
        "05 / 自动算分", "总榜与今晚牧场算分 · 按鸡汇总两步散场清分",
        "3 局自动汇总 · Bitmask DP 散场清分仅需 2 步 · 100% 平衡",
        "06 / 网页联机", "网页端一键开桌扫码协作 · 桌面昵称与楼层零点击同步",
        "hd.thewzy.com 一键开桌 · 6 位房号与双二维码",
        "填入房号零点击同步 · 已按选人楼层自动分组 (1F-5F)",
        "07 / 网页结算", "赛后自动推送核对 · 牧场鸡羊牛最少步数清分",
        "1F-5F 自动映射 5/5 人 · 3F B组自动标明单人×2",
        "牧场视图 鸡/羊/牛 · 桌面网页同口径 · 两步清分 100% 平衡",
        "08 / 更多特性", "置顶悬浮窗 HUD · 暖羊皮纸浅色 · >2/3 系数投票",
        "无边框游戏内置顶悬浮窗 (1F-5F)", "暖炭灰暗色 / 暖羊皮纸浅色一键切换",
        "系数投票严格 >2/3 生效 · 当事回避", "内置桌面一键自动更新检查",
        "海克斯大乱斗 · 牧场算分 & 桌面助手 v2.5.3",
        "自动识别 212 楼层 · 精准对英雄伤害 · 鸡羊牛牧场算分与最少步数清分",
        "9.25 MB", "单文件免安装 · 双击即用",
        "本地只读", "纯虚拟统计 · 零侵入干扰",
        "MIT 开源", "免费使用 · 支持自动更新",
        "在线网页端 & 高速直连下载：https://hd.thewzy.com",
        "GitHub 开源仓库：github.com/ekko030120/hex-aram-ledger",
        "点赞 · 投币 · 收藏   支持开源免费海斗工具！",
    ]
    for i, s in enumerate(onscreen):
        assert_compliant(f"onscreen:{i}", s)
    print(f"[PASS] Zero-sensitive-word & zero-real-IGN check passed on all {len(onscreen)} on-screen strings.")


def main() -> None:
    validate_all_onscreen_strings()

    timeline_path = AUDIO_DIR / "timeline.json"
    master_wav = AUDIO_DIR / "master_mix.wav"
    if not timeline_path.is_file() or not master_wav.is_file():
        raise FileNotFoundError("Run promo/generate_tutorial_audio.py first!")

    tl = json.loads(timeline_path.read_text(encoding="utf-8"))
    total_sec = float(tl["total_sec"])
    scenes = tl["scenes"]
    total_frames = int(math.ceil(total_sec * FPS))

    print(f"[1/3] Preparing studio assets ({W}x{H} @ {FPS}fps, {total_frames} frames, {total_sec:.2f}s)...")
    studio = make_studio_base()
    emblem = Image.open(FAVICON_PATH).convert("RGBA")

    win_l1, _ = make_framed_window(SHOTS_DIR / "01_lobby_1p.png", 1120)
    win_l3, _ = make_framed_window(SHOTS_DIR / "02_lobby_3p.png", 1120)
    win_l5, _ = make_framed_window(SHOTS_DIR / "03_lobby_5p.png", 1120)
    win_cs, _ = make_framed_window(SHOTS_DIR / "04_champselect_212.png", 1130, border_rgba=(91, 185, 140, 175))
    win_r1, _ = make_framed_window(SHOTS_DIR / "05_settle_r1.png", 825, border_rgba=(217, 119, 87, 165))
    win_r2, _ = make_framed_window(SHOTS_DIR / "06_settle_r2.png", 825, border_rgba=(217, 119, 87, 165))
    win_lb, _ = make_framed_window(SHOTS_DIR / "07_leaderboard_ledger.png", 1015, border_rgba=(229, 185, 92, 168))
    win_qr, _ = make_framed_window(SHOTS_DIR / "08_web_room_qr.png", 1140, border_rgba=(91, 185, 140, 165))
    win_wsync, _ = make_framed_window(SHOTS_DIR / "09_web_212_floor_sync.png", 1090, border_rgba=(229, 185, 92, 170))
    win_wimp, _ = make_framed_window(SHOTS_DIR / "10b_web_auto_import_table.png", 1090, border_rgba=(91, 185, 140, 170))
    win_wranch, _ = make_framed_window(SHOTS_DIR / "11_web_ranch_settlement.png", 1045, border_rgba=(229, 185, 92, 175))
    win_light, _ = make_framed_window(SHOTS_DIR / "13_light_theme_vote.png", 1040, border_rgba=(201, 100, 66, 160))
    win_hud, _ = make_framed_window(SHOTS_DIR / "12_hud_champselect.png", 500, radius=18, border_rgba=(91, 185, 140, 185))

    build_cover(studio, emblem, win_cs, win_lb)

    rng = np.random.default_rng(2531)
    particles = [
        (float(rng.uniform(40, W - 40)), float(rng.uniform(0, H)), float(rng.uniform(14, 42)), float(rng.uniform(2.0, 4.5)), int(rng.integers(0, 2)))
        for _ in range(30)
    ]

    intro_ghost = win_cs.resize((1340, int(1340 * win_cs.height / win_cs.width)), Image.Resampling.LANCZOS)
    intro_ghost = intro_ghost.filter(ImageFilter.GaussianBlur(6))
    intro_ghost.putalpha(intro_ghost.getchannel("A").point(lambda v: int(v * 0.18)))

    print(f"[2/3] Streaming {total_frames} frames directly into ffmpeg H.264/AAC encoder...", flush=True)
    studio_rgb = studio.convert("RGB")

    ff_log = PROMO_DIR / "ffmpeg_tutorial_render.log"
    ff_err_file = ff_log.open("wb")
    ff = subprocess.Popen(
        [
            "ffmpeg", "-y",
            "-f", "rawvideo", "-vcodec", "rawvideo", "-pix_fmt", "rgb24",
            "-s", f"{W}x{H}", "-r", str(FPS), "-i", "pipe:0",
            "-i", str(master_wav),
            "-map", "0:v:0", "-map", "1:a:0",
            "-c:v", "libx264", "-preset", "medium", "-crf", "18",
            "-pix_fmt", "yuv420p", "-profile:v", "high", "-level:v", "4.1",
            "-c:a", "aac", "-b:a", "192k", "-ar", "48000",
            "-movflags", "+faststart", "-shortest",
            str(OUT_MP4),
        ],
        stdin=subprocess.PIPE, stdout=subprocess.DEVNULL, stderr=ff_err_file,
    )
    assert ff.stdin is not None

    win_cy = 538

    try:
        scene_idx = 0
        for fi in range(total_frames):
            t = fi / FPS
            while scene_idx + 1 < len(scenes) and t >= scenes[scene_idx]["end"]:
                scene_idx += 1
            sc = scenes[scene_idx]
            sid = sc["id"]
            dur = max(0.001, sc["end"] - sc["start"])
            p = max(0.0, min(1.0, (t - sc["start"]) / dur))

            frame = studio_rgb.copy()
            draw_embers(frame, t, particles)

            if sid == "intro":
                blit(frame, intro_ghost, (W - intro_ghost.width) // 2, 130)
                ep = ease_out_cubic(min(1.0, p / 0.18))
                blit(frame, emblem.resize((96, 96), Image.Resampling.LANCZOS), (W - 96) // 2, 76 + int((1 - ep) * 22))
                draw = ImageDraw.Draw(frame, "RGBA")
                draw_centered_text(draw, W // 2, 194 + int((1 - ep) * 18), "海克斯大乱斗 · 桌面端 + 网页端完整教程", F_HERO, (*C_TEXT, int(255 * ep)))
                draw_centered_text(draw, W // 2, 266 + int((1 - ep) * 14), "v2.5.3 自动认 212 楼层 · 牧场算分与最少步数清分演示", load_font(30, True), (*C_ACCENT_BRIGHT, int(255 * ep)))

                cards = [
                    ("亮点 #1", "进对局自动识别 1F-5F 与 212", ["选人阶段 / 途中启动全场景自动锁楼层", "1-2楼 A组 · 3楼 B组(×2) · 4-5楼 C组"], C_OK, C_OK_BRIGHT),
                    ("亮点 #2", "赛后自动牧场算分与全局最优清分", ["自动抓取对英雄伤害，支持分/鸡/羊/牛", "桌面与网页同用 Bitmask DP 最少步数清分"], C_ACCENT, C_ACCENT_BRIGHT),
                    ("案例演示", "炫神 / 石页 / 迷离之道 / 冰块哥 / 酱油瓶", ["全程本地只读接口 · 纯虚拟趣味统计", "桌面端 + 网页端 hd.thewzy.com 全打通"], C_GOLD, C_GOLD_BRIGHT),
                ]
                cw, ch, gap = 530, 195, 34
                sx = (W - (cw * 3 + gap * 2)) // 2
                for ci, (tg, tt, lns, ac, ab) in enumerate(cards):
                    cp = ease_out_cubic(min(1.0, max(0.0, (p - (0.14 + ci * 0.12)) / 0.18)))
                    draw_info_card(frame, sx + ci * (cw + gap), 380 + int((1 - cp) * 26), cw, ch, tg, tt, lns, cp, ac, ab)

            elif sid == "lobby":
                draw_header_ribbon(frame, "01 / 房间检测", "大厅实时人数检测 · 1人 / 3人 / 5人自动适配", p, C_OK, C_OK_BRIGHT)
                if p < 0.34:
                    lp = p / 0.34
                    ep = ease_out_cubic(min(1.0, lp / 0.25))
                    box = paste_scaled_centered(frame, win_l1, W // 2, win_cy + int((1 - ep) * 22), scale=0.97 + 0.03 * ep)
                    draw_pill(frame, W // 2, box[1] - 4, "当前 1 人：单排防污染自动开启", F_BADGE, bg=(91, 185, 140, int(238 * ep)), fg=(255, 255, 255, int(255 * ep)), pad_x=22, pad_y=7, centered=True)
                elif p < 0.67:
                    lp = (p - 0.34) / 0.33
                    ep = ease_out_cubic(min(1.0, lp / 0.24))
                    box = paste_scaled_centered(frame, win_l3, W // 2, win_cy + int((1 - ep) * 18), scale=0.98 + 0.02 * ep)
                    draw_pill(frame, W // 2, box[1] - 4, "当前 3 人：自动切换各自为战", F_BADGE, bg=(217, 119, 87, int(238 * ep)), fg=(255, 255, 255, int(255 * ep)), pad_x=22, pad_y=7, centered=True)
                else:
                    lp = (p - 0.67) / 0.33
                    ep = ease_out_cubic(min(1.0, lp / 0.24))
                    box = paste_scaled_centered(frame, win_l5, W // 2, win_cy + int((1 - ep) * 18), scale=0.98 + 0.02 * ep)
                    draw_pill(frame, W // 2, box[1] - 4, "当前 5 人：自动切回 212 分组就绪", F_BADGE, bg=(184, 134, 42, int(242 * ep)), fg=(255, 252, 240, int(255 * ep)), pad_x=22, pad_y=7, centered=True)

            elif sid == "auto212":
                draw_header_ribbon(frame, "02 / 自动212", "进对局自动识别 1F-5F 楼层 · 212 自动排组零手调", p, C_OK, C_OK_BRIGHT)
                ep = ease_out_cubic(min(1.0, p / 0.16))
                box = paste_scaled_centered(frame, win_cs, W // 2, win_cy + int((1 - ep) * 24), scale=0.97 + 0.03 * ep + 0.012 * p)
                bw, bh = box[2] - box[0], box[3] - box[1]
                if 0.16 < p < 0.56:
                    sa = min(1.0, (p - 0.16) / 0.08) * min(1.0, (0.56 - p) / 0.08)
                    draw_spotlight_box(frame, (box[0] + int(bw * 0.06), box[1] + int(bh * 0.40), box[0] + int(bw * 0.94), box[1] + int(bh * 0.555)), t, sa, C_OK, C_OK_BRIGHT)
                elif p >= 0.56:
                    sa = min(1.0, (p - 0.56) / 0.10)
                    draw_spotlight_box(frame, (box[0] + int(bw * 0.06), box[1] + int(bh * 0.56), box[0] + int(bw * 0.94), box[1] + int(bh * 0.92)), t, sa, C_ACCENT, C_ACCENT_BRIGHT)
                if p > 0.20:
                    pa = min(1.0, (p - 0.20) / 0.10)
                    draw_pill(frame, W // 2, box[1] - 4, "1F-5F 楼层已锁定 · A组(1-2楼) / B组(3楼×2) / C组(4-5楼) 自动就位", F_BADGE, bg=(42, 138, 96, int(242 * pa)), fg=(255, 255, 255, int(255 * pa)), pad_x=22, pad_y=7, centered=True)

            elif sid == "demo_r1":
                draw_header_ribbon(frame, "03 / 第1局演示", "第 1 局伤害实测 · 精准伤害结算 + 本局算分", p, C_ACCENT, C_ACCENT_BRIGHT)
                ep = ease_out_cubic(min(1.0, p / 0.15))
                box = paste_scaled_centered(frame, win_r1, 560, win_cy + int((1 - ep) * 24), scale=0.97 + 0.03 * ep)
                bw, bh = box[2] - box[0], box[3] - box[1]
                if 0.15 < p < 0.60:
                    sa = min(1.0, (p - 0.15) / 0.08) * min(1.0, (0.60 - p) / 0.08)
                    draw_spotlight_box(frame, (box[0] + int(bw * 0.05), box[1] + int(bh * 0.31), box[0] + int(bw * 0.95), box[1] + int(bh * 0.53)), t, sa, C_ACCENT, C_ACCENT_BRIGHT)
                elif p >= 0.60:
                    sa = min(1.0, (p - 0.60) / 0.09)
                    draw_spotlight_box(frame, (box[0] + int(bw * 0.05), box[1] + int(bh * 0.82), box[0] + int(bw * 0.95), box[1] + int(bh * 0.96)), t, sa, C_GOLD, C_GOLD_BRIGHT)

                rx = 1040
                draw_info_card(frame, rx, 190, 780, 175, "原始伤害第一", "4F 炫神 (不落魔锋)", ["原始对英雄伤害 66,417 · 全队最高", "同组 5F 酱油瓶 28,001 · C组总计 94,418"], ease_out_cubic(min(1.0, max(0.0, (p - 0.10) / 0.16))), C_ACCENT, C_ACCENT_BRIGHT)
                draw_info_card(frame, rx, 390, 780, 175, "212 单人双倍反超", "3F 石页 (暗黑元首)", ["原始 66,351 × 单人双倍 = 132,702 胜出", "同刻度双层横条：原始 25.3% → 最终 40.3%"], ease_out_cubic(min(1.0, max(0.0, (p - 0.30) / 0.16))), C_OK, C_OK_BRIGHT)
                draw_info_card(frame, rx, 590, 780, 185, "本局自动算分", "本局牧场自动算分", ["C 组向 B 组记分 · 每人记 1 鸡", "散场统一在总榜自动汇总清分"], ease_out_cubic(min(1.0, max(0.0, (p - 0.56) / 0.16))), C_GOLD, C_GOLD_BRIGHT)

            elif sid == "demo_r2":
                draw_header_ribbon(frame, "04 / 多局回看", "第 2 局实测 · 1F 迷离之道 119,749 伤害领跑", p, C_ACCENT, C_ACCENT_BRIGHT)
                ep = ease_out_cubic(min(1.0, p / 0.16))
                box = paste_scaled_centered(frame, win_r2, 560, win_cy + int((1 - ep) * 22), scale=0.97 + 0.03 * ep)
                bw, bh = box[2] - box[0], box[3] - box[1]
                if p > 0.18:
                    sa = min(1.0, (p - 0.18) / 0.10)
                    draw_spotlight_box(frame, (box[0] + int(bw * 0.21), box[1] + int(bh * 0.095), box[0] + int(bw * 0.39), box[1] + int(bh * 0.15)), t, sa, C_GOLD, C_GOLD_BRIGHT)
                    draw_spotlight_box(frame, (box[0] + int(bw * 0.05), box[1] + int(bh * 0.42), box[0] + int(bw * 0.95), box[1] + int(bh * 0.55)), t, sa, C_ACCENT, C_ACCENT_BRIGHT)

                rx = 1040
                draw_info_card(frame, rx, 240, 780, 195, "多局不漏记", "切局器回看第 2 / 3 局", ["1F 迷离之道 (无极剑圣) 29/14/22", "A 组总计 133,940 拿下第 2 局"], ease_out_cubic(min(1.0, max(0.0, (p - 0.12) / 0.18))), C_ACCENT, C_ACCENT_BRIGHT)
                draw_info_card(frame, rx, 470, 780, 195, "随时切换重算", "4F 炫神 (未来守护者) 57,889", ["每局自动记录，随时切换原局重算", "自动识别 3 分钟重开局不计入总榜"], ease_out_cubic(min(1.0, max(0.0, (p - 0.38) / 0.18))), C_OK, C_OK_BRIGHT)

            elif sid == "desktop_ledger":
                draw_header_ribbon(frame, "05 / 自动算分", "总榜与今晚牧场算分 · 按鸡汇总两步散场清分", p, C_GOLD, C_GOLD_BRIGHT)
                ep = ease_out_cubic(min(1.0, p / 0.15))
                box = paste_scaled_centered(frame, win_lb, W // 2, win_cy + int((1 - ep) * 24), scale=0.97 + 0.03 * ep + 0.012 * p)
                bw, bh = box[2] - box[0], box[3] - box[1]
                if p > 0.18:
                    sa = min(1.0, (p - 0.18) / 0.10)
                    draw_spotlight_box(frame, (box[0] + int(bw * 0.05), box[1] + int(bh * 0.31), box[0] + int(bw * 0.95), box[1] + int(bh * 0.625)), t, sa, C_GOLD, C_GOLD_BRIGHT)
                    draw_pill(frame, W // 2, box[1] - 4, "3 局自动汇总 · Bitmask DP 散场清分仅需 2 步 · 100% 平衡", F_BADGE, bg=(184, 134, 42, int(244 * sa)), fg=(255, 252, 240, int(255 * sa)), pad_x=24, pad_y=7, centered=True)

            elif sid == "web_sync":
                draw_header_ribbon(frame, "06 / 网页联机", "网页端一键开桌扫码协作 · 桌面昵称与楼层零点击同步", p, C_OK, C_OK_BRIGHT)
                if p < 0.44:
                    lp = p / 0.44
                    ep = ease_out_cubic(min(1.0, lp / 0.24))
                    box = paste_scaled_centered(frame, win_qr, W // 2, win_cy + int((1 - ep) * 22), scale=0.97 + 0.03 * ep)
                    draw_pill(frame, W // 2, box[1] - 4, "hd.thewzy.com 一键开桌 · 6 位房号与双二维码", F_BADGE, bg=(42, 138, 96, int(242 * ep)), fg=(255, 255, 255, int(255 * ep)), pad_x=24, pad_y=7, centered=True)
                else:
                    lp = (p - 0.44) / 0.56
                    ep = ease_out_cubic(min(1.0, lp / 0.22))
                    box = paste_scaled_centered(frame, win_wsync, W // 2, win_cy + int((1 - ep) * 22), scale=0.97 + 0.03 * ep + 0.01 * lp)
                    bw, bh = box[2] - box[0], box[3] - box[1]
                    if lp > 0.16:
                        sa = min(1.0, (lp - 0.16) / 0.14)
                        draw_spotlight_box(frame, (box[0] + int(bw * 0.095), box[1] + int(bh * 0.208), box[0] + int(bw * 0.905), box[1] + int(bh * 0.395)), t, sa, C_OK, C_OK_BRIGHT)
                    draw_pill(frame, W // 2, box[1] - 4, "填入房号零点击同步 · 已按选人楼层自动分组 (1F-5F)", F_BADGE, bg=(184, 134, 42, int(244 * ep)), fg=(255, 252, 240, int(255 * ep)), pad_x=24, pad_y=7, centered=True)

            elif sid == "web_ranch":
                draw_header_ribbon(frame, "07 / 网页结算", "赛后自动推送核对 · 牧场鸡羊牛最少步数清分", p, C_GOLD, C_GOLD_BRIGHT)
                if p < 0.48:
                    lp = p / 0.48
                    ep = ease_out_cubic(min(1.0, lp / 0.22))
                    box = paste_scaled_centered(frame, win_wimp, W // 2, win_cy + int((1 - ep) * 22), scale=0.97 + 0.03 * ep)
                    bw, bh = box[2] - box[0], box[3] - box[1]
                    if lp > 0.18:
                        sa = min(1.0, (lp - 0.18) / 0.12)
                        draw_spotlight_box(frame, (box[0] + int(bw * 0.10), box[1] + int(bh * 0.48), box[0] + int(bw * 0.90), box[1] + int(bh * 0.91)), t, sa, C_OK, C_OK_BRIGHT)
                    draw_pill(frame, W // 2, box[1] - 4, "1F-5F 自动映射 5/5 人 · 3F B组自动标明单人×2", F_BADGE, bg=(42, 138, 96, int(242 * ep)), fg=(255, 255, 255, int(255 * ep)), pad_x=24, pad_y=7, centered=True)
                else:
                    lp = (p - 0.48) / 0.52
                    ep = ease_out_cubic(min(1.0, lp / 0.22))
                    box = paste_scaled_centered(frame, win_wranch, W // 2, win_cy + int((1 - ep) * 22), scale=0.97 + 0.03 * ep + 0.01 * lp)
                    bw, bh = box[2] - box[0], box[3] - box[1]
                    if lp > 0.16:
                        sa = min(1.0, (lp - 0.16) / 0.14)
                        draw_spotlight_box(frame, (box[0] + int(bw * 0.10), box[1] + int(bh * 0.395), box[0] + int(bw * 0.90), box[1] + int(bh * 0.62)), t, sa, C_GOLD, C_GOLD_BRIGHT)
                    draw_pill(frame, W // 2, box[1] - 4, "牧场视图 鸡/羊/牛 · 桌面网页同口径 · 两步清分 100% 平衡", F_BADGE, bg=(184, 134, 42, int(244 * ep)), fg=(255, 252, 240, int(255 * ep)), pad_x=24, pad_y=7, centered=True)

            elif sid == "extras":
                draw_header_ribbon(frame, "08 / 更多特性", "置顶悬浮窗 HUD · 暖羊皮纸浅色 · >2/3 系数投票", p, C_ACCENT, C_ACCENT_BRIGHT)
                ep = ease_out_cubic(min(1.0, p / 0.16))
                paste_scaled_centered(frame, win_light, 645, win_cy + int((1 - ep) * 24), scale=0.96)

                hp = ease_out_cubic(min(1.0, max(0.0, (p - 0.14) / 0.20)))
                hud_cx = 1520 + int((1 - hp) * 120)
                hud_cy = 390 + int(math.sin(t * 2.5) * 6)
                paste_scaled_centered(frame, win_hud, hud_cx, hud_cy, scale=1.0)
                draw_pill(frame, hud_cx, hud_cy - 230, "无边框游戏内置顶悬浮窗 (1F-5F)", F_BADGE, bg=(42, 138, 96, int(240 * hp)), fg=(255, 255, 255, int(255 * hp)), pad_x=20, pad_y=7, centered=True)

                chips = [
                    "暖炭灰暗色 / 暖羊皮纸浅色一键切换",
                    "系数投票严格 >2/3 生效 · 当事回避",
                    "内置桌面一键自动更新检查",
                ]
                cy_c = 640
                for idx_c, txt_c in enumerate(chips):
                    cp = ease_out_cubic(min(1.0, max(0.0, (p - (0.24 + idx_c * 0.12)) / 0.18)))
                    if cp > 0.02:
                        draw_pill(frame, hud_cx, cy_c + int((1 - cp) * 16), txt_c, F_BODY, bg=(36, 36, 34, int(240 * cp)), fg=(244, 242, 236, int(255 * cp)), border=(217, 119, 87, int(175 * cp)), pad_x=22, pad_y=10, centered=True)
                    cy_c += 62

            elif sid == "outro":
                ep = ease_out_cubic(min(1.0, p / 0.18))
                blit(frame, emblem.resize((100, 100), Image.Resampling.LANCZOS), (W - 100) // 2, 70 + int((1 - ep) * 22))
                draw = ImageDraw.Draw(frame, "RGBA")
                draw_centered_text(draw, W // 2, 190 + int((1 - ep) * 16), "海克斯大乱斗 · 牧场算分 & 桌面助手 v2.5.3", F_HERO, (*C_TEXT, int(255 * ep)))
                draw_centered_text(draw, W // 2, 264 + int((1 - ep) * 14), "自动识别 212 楼层 · 精准对英雄伤害 · 鸡羊牛牧场算分与最少步数清分", load_font(28, True), (*C_TEXT_SEC, int(255 * ep)))

                cards = [
                    ("9.25 MB", "单文件免安装 · 双击即用"),
                    ("本地只读", "纯虚拟统计 · 零侵入干扰"),
                    ("MIT 开源", "免费使用 · 支持自动更新"),
                ]
                cw, ch, gap = 390, 138, 34
                sx = (W - (cw * 3 + gap * 2)) // 2
                for ci, (bv, dv) in enumerate(cards):
                    cp = ease_out_cubic(min(1.0, max(0.0, (p - (0.12 + ci * 0.08)) / 0.16)))
                    if cp > 0.02:
                        ov = Image.new("RGBA", (cw + 4, ch + 4), (0, 0, 0, 0))
                        od = ImageDraw.Draw(ov)
                        od.rounded_rectangle([1, 1, cw + 1, ch + 1], radius=20, fill=(42, 41, 38, int(236 * cp)), outline=(217, 119, 87, int(160 * cp)), width=2)
                        draw_centered_text(od, cw // 2, 22, bv, F_KPI, (*C_ACCENT_BRIGHT, int(255 * cp)))
                        draw_centered_text(od, cw // 2, 86, dv, F_BADGE, (*C_TEXT_SEC, int(255 * cp)))
                        blit(frame, ov, sx + ci * (cw + gap), 336 + int((1 - cp) * 20))

                up = ease_out_cubic(min(1.0, max(0.0, (p - 0.28) / 0.18)))
                if up > 0.02:
                    draw_pill(frame, W // 2, 518 + int((1 - up) * 16), "在线网页端 & 高速直连下载：https://hd.thewzy.com", F_URL, bg=(36, 36, 34, int(244 * up)), fg=(246, 244, 238, int(255 * up)), border=(91, 185, 140, int(195 * up)), pad_x=34, pad_y=12, centered=True)
                    draw_pill(frame, W // 2, 594 + int((1 - up) * 16), "GitHub 开源仓库：github.com/ekko030120/hex-aram-ledger", F_URL, bg=(36, 36, 34, int(244 * up)), fg=(245, 222, 170, int(255 * up)), border=(229, 185, 92, int(185 * up)), pad_x=32, pad_y=12, centered=True)
                    draw_pill(frame, W // 2, 676 + int((1 - up) * 16), "点赞 · 投币 · 收藏   支持开源免费海斗工具！", load_font(30, True), bg=(217, 119, 87, int(244 * up)), fg=(255, 255, 255, int(255 * up)), pad_x=42, pad_y=15, centered=True)

            sub_alpha = 0.0
            if sc["vo_start"] - 0.05 <= t <= sc["vo_end"] + 0.22:
                fi_a = min(1.0, max(0.0, (t - (sc["vo_start"] - 0.05)) / 0.16))
                fo_a = min(1.0, max(0.0, ((sc["vo_end"] + 0.22) - t) / 0.18))
                sub_alpha = min(fi_a, fo_a)
            draw_subtitle(frame, sc["subtitle"], sub_alpha)

            if t < 0.35:
                arr = np.asarray(frame, dtype=np.float32) * ease_out_cubic(t / 0.35)
                raw_bytes = arr.astype(np.uint8).tobytes()
            elif total_sec - t < 0.55:
                arr = np.asarray(frame, dtype=np.float32) * ease_out_cubic(max(0.0, (total_sec - t) / 0.55))
                raw_bytes = arr.astype(np.uint8).tobytes()
            else:
                raw_bytes = frame.tobytes()

            ff.stdin.write(raw_bytes)
            if fi % 300 == 0 or fi == total_frames - 1:
                print(f"      Rendered frame {fi + 1}/{total_frames} ({(fi + 1) * 100 // total_frames}%)", flush=True)

        ff.stdin.close()
        rc = ff.wait()
        ff_err_file.close()
        if rc != 0:
            raise RuntimeError(f"ffmpeg failed (exit {rc}): {ff_log.read_text(encoding='utf-8', errors='replace')[-1000:]}")
    finally:
        if not ff_err_file.closed:
            ff_err_file.close()
        if ff.poll() is None:
            ff.kill()

    size_mb = OUT_MP4.stat().st_size / (1024 * 1024)
    print(f"[3/3] [OK] Rendered {OUT_MP4} ({size_mb:.2f} MB, 1920x1080 30fps H.264/AAC)", flush=True)


if __name__ == "__main__":
    main()

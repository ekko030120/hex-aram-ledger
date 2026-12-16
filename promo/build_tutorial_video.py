#!/usr/bin/env python3
"""
Render the standalone full-feature 1080p 30fps v2.5.3 Bilibili Main Intro & Onboarding Video
(promo/hex-aram-tutorial-v253.mp4) and high-CTR Cover (promo/bilibili-cover-v253.png + promo/bilibili-cover.png),
designed for directly replacing the source video of BV1QzUFzxEwN.

Showcases every Desktop EXE v2.5.3 + Web (https://hd.thewzy.com) feature and hands-on workflow using
5 virtual streamer aliases (炫神 / 石页 / 迷离之道 / 冰块哥 / 酱油瓶) over real Hex ARAM match data.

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
F_TITLE = load_font(36, True)
F_SUBTITLE = load_font(28, True)
F_SUBTITLE_SM = load_font(24, True)
F_CARD_TITLE = load_font(25, True)
F_BADGE = load_font(21, True)
F_BODY = load_font(20, False)
F_SMALL = load_font(18, False)
F_URL = load_font(23, True)
F_KPI = load_font(40, True)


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
        fill=(34, 34, 32, int(238 * a)),
        outline=(accent[0], accent[1], accent[2], int(168 * a)), width=2,
    )
    tb = od.textbbox((0, 0), tag, font=F_SMALL)
    tw = (tb[2] - tb[0]) + 22
    od.rounded_rectangle(
        [20, 16, 20 + tw, 44], radius=14,
        fill=(accent[0], accent[1], accent[2], int(46 * a)),
        outline=(accent[0], accent[1], accent[2], int(185 * a)), width=1,
    )
    od.text((31 - tb[0], 20 - tb[1]), tag, font=F_SMALL, fill=(*accent_bright, int(255 * a)))
    od.text((20, 54), title, font=F_CARD_TITLE, fill=(246, 244, 238, int(255 * a)))
    ly = 95
    for ln in lines:
        od.text((20, ly), ln, font=F_BODY, fill=(202, 198, 188, int(255 * a)))
        ly += 32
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
    y_base = 28 + y_off

    od.rounded_rectangle(
        [x0, y_base + 4, x0 + tag_w, y_base + 4 + tag_h], radius=19,
        fill=(accent[0], accent[1], accent[2], int(46 * p)),
        outline=(accent[0], accent[1], accent[2], int(198 * p)), width=2,
    )
    od.text(
        (x0 + 14 - b_tag[0], y_base + 4 + (tag_h - (b_tag[3] - b_tag[1])) // 2 - b_tag[1]),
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
    font = F_SUBTITLE
    bbox = od.textbbox((0, 0), text, font=font)
    if (bbox[2] - bbox[0]) > W - 180:
        font = F_SUBTITLE_SM
        bbox = od.textbbox((0, 0), text, font=font)
    tw, th = bbox[2] - bbox[0], bbox[3] - bbox[1]
    pad_x, pad_y = 30, 12
    pw, ph = tw + pad_x * 2, th + pad_y * 2
    x0, y0 = (W - pw) // 2, (98 - ph) // 2
    od.rounded_rectangle(
        [x0, y0, x0 + pw, y0 + ph], radius=ph // 2,
        fill=(18, 18, 16, int(228 * a)),
        outline=(217, 119, 87, int(144 * a)), width=2,
    )
    od.text((x0 + pad_x - bbox[0], y0 + pad_y - bbox[1]), text, font=font, fill=(248, 246, 240, int(255 * a)))
    blit(canvas, ov, 0, H - 102)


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
    shadow_pad: int = 34,
) -> tuple[int, int, int, int]:
    """Paste a framed window centered at (cx, cy) and return the EXACT inner screenshot rect (excluding shadow_pad)."""
    if abs(scale - 1.0) > 0.002:
        cur = img.resize((max(2, int(round(img.width * scale))), max(2, int(round(img.height * scale)))), Image.Resampling.BILINEAR)
    else:
        cur = img
    x0, y0 = cx - cur.width // 2, cy - cur.height // 2
    blit(canvas, cur, x0, y0)
    pad = int(round(shadow_pad * scale))
    return (x0 + pad, y0 + pad, x0 + cur.width - pad, y0 + cur.height - pad)


def spot_from_norm(img_box: tuple[int, int, int, int], nr: list[float] | tuple[float, float, float, float]) -> tuple[int, int, int, int]:
    """Convert normalized [x0, y0, x1, y1] viewport coords into exact pixel coords inside img_box."""
    ix0, iy0, ix1, iy1 = img_box
    iw = ix1 - ix0
    ih = iy1 - iy0
    return (
        int(round(ix0 + nr[0] * iw)),
        int(round(iy0 + nr[1] * ih)),
        int(round(ix0 + nr[2] * iw)),
        int(round(iy0 + nr[3] * ih)),
    )


def active_caption(sc: dict, t: float) -> tuple[str, float]:
    """Return (caption_text, alpha) synchronized to the exact spoken segment at timestamp t."""
    segs = sc.get("segments")
    if not segs:
        sub_alpha = 0.0
        if sc["vo_start"] - 0.05 <= t <= sc["vo_end"] + 0.22:
            fi_a = min(1.0, max(0.0, (t - (sc["vo_start"] - 0.05)) / 0.16))
            fo_a = min(1.0, max(0.0, ((sc["vo_end"] + 0.22) - t) / 0.18))
            sub_alpha = min(fi_a, fo_a)
        return sc.get("subtitle", ""), sub_alpha

    for i, seg in enumerate(segs):
        st = float(seg["start"])
        en = float(seg["end"])
        next_st = float(segs[i + 1]["start"]) if i + 1 < len(segs) else en + 0.24
        vis_end = min(en + 0.20, next_st - 0.02) if i + 1 < len(segs) else en + 0.22
        if st - 0.04 <= t <= vis_end:
            fi_a = min(1.0, max(0.0, (t - (st - 0.04)) / 0.10))
            fo_a = min(1.0, max(0.0, (vis_end - t) / 0.12))
            return seg["caption"], min(fi_a, fo_a)
    return "", 0.0


def build_cover(studio: Image.Image, emblem: Image.Image, shot_212: Image.Image, shot_lb: Image.Image) -> None:
    """Render 1920x1080 zero-sensitive-word & zero-real-IGN standalone Bilibili cover."""
    cover_texts = [
        "海克斯大乱斗 · v2.5.3 MIT 开源免费",
        "212 自动认楼层",
        "牧场算分全功能",
        "桌面端 + 网页端双端联动 · 从零上手使用指南",
        "进对局自动识 1F-5F 与 212 · 精准伤害 + 三禁海克斯",
        "把挂单挑 / >2/3 投票 / 鸡羊牛 Bitmask DP 两步清分",
        "9.25 MB 双击即用 · 本地只读零侵入 · 纯虚拟统计",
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
        sd.rectangle([x, 0, x + 8, H], fill=(16, 16, 14, int(222 * (ratio ** 1.15))))
    cover = Image.alpha_composite(cover, scrim)

    lx = 76
    cover.alpha_composite(emblem.resize((58, 58), Image.Resampling.LANCZOS), (lx, 78))
    draw = ImageDraw.Draw(cover)
    draw.text((lx + 76, 88), cover_texts[0], font=load_font(28, True), fill=C_GOLD_BRIGHT)

    f1 = load_font(104, True)
    f2 = load_font(104, True)
    draw.text((lx + 4, 182), cover_texts[1], font=f1, fill=(0, 0, 0, 160))
    draw.text((lx, 178), cover_texts[1], font=f1, fill=C_TEXT)
    draw.text((lx + 4, 312), cover_texts[2], font=f2, fill=(0, 0, 0, 165))
    draw.text((lx, 308), cover_texts[2], font=f2, fill=C_ACCENT)

    draw.rounded_rectangle([lx, 460, lx + 175, 470], radius=5, fill=C_ACCENT)
    draw.rounded_rectangle([lx + 188, 460, lx + 305, 470], radius=5, fill=C_OK)

    draw.text((lx, 494), cover_texts[3], font=load_font(29, True), fill=C_TEXT_SEC)

    pill_y = 582
    pills = [
        (cover_texts[4], (91, 185, 140, 48), C_OK_BRIGHT, (91, 185, 140, 210)),
        (cover_texts[5], (217, 119, 87, 54), C_ACCENT_BRIGHT, (217, 119, 87, 215)),
        (cover_texts[6], (229, 185, 92, 44), C_GOLD_BRIGHT, (229, 185, 92, 200)),
    ]
    f_cp = load_font(25, True)
    for label, bg, fg, bd in pills:
        draw_pill(cover, lx, pill_y, label, f_cp, bg=bg, fg=(*fg, 255), border=bd, pad_x=22, pad_y=13)
        pill_y += 86

    draw.text((lx, 948), cover_texts[7], font=load_font(22, True), fill=(184, 180, 170, 255))
    cover.convert("RGB").save(OUT_COVER, format="PNG", optimize=True)
    shutil.copy2(OUT_COVER, README_COVER)
    print(f"[OK] Saved Bilibili 1920x1080 cover -> {OUT_COVER} & {README_COVER}")


def validate_all_onscreen_strings() -> None:
    """Assert 0 forbidden words & 0 real IGNs across EVERY hardcoded on-screen text string in the video."""
    onscreen = [
        "海克斯大乱斗 · 牧场算分 & 伤害统计助手",
        "v2.5.3 免费开源 · 桌面端 + 网页端双端联动全功能上手指南",
        "Windows 桌面端", "9.25 MB 免安装 · 双击即用",
        "本地只读接口 · 自动抓伤害与 1F-5F", "212 / 2+2 / 各自为战 / 十人自定义全支持",
        "网页端多桌联机", "hd.thewzy.com 扫码同看",
        "手机电脑免安装 · 6 位房号零点击同步", "鸡羊牛牧场计数 · 伤害凑十趣味玩法",
        "案例演示声明", "炫神 / 石页 / 迷离之道 / 冰块哥 / 酱油瓶",
        "5 位虚拟主播名 + 真实大乱斗伤害数据", "纯虚拟趣味统计 · MIT 协议开源免费",
        "01 / 桌面上手", "首次使用声明确认 · 大厅实时人数自动检测",
        "步骤 1：双击启动 → 确认本地只读与纯虚拟统计使用须知",
        "步骤 2 · 当前 1 人：单排防污染门禁自动开启",
        "当前 3 人：自动切换各自为战，零手填名单",
        "当前 5 人：自动切回 212 分组就绪",
        "02 / 自动212", "进对局自动识别 1F-5F 楼层（含局中自举）· 模式切换与备注",
        "顶部一键切换 212 / 2+2 / 各自为战 / 十人自定义 · 点小铅笔写主播备注",
        "选人或局中启动均自动锁 1F-5F · A组(1-2楼) / B组(3楼×2) / C组(4-5楼)",
        "03 / 把挂与投票", "独立 1v1 持续把挂与单局单挑 · 系数投票严格 >2/3 生效",
        "持续把挂 & 单局单挑", "任意几比几伤害比透明列式",
        "持续把挂：每局自动结算并累计今晚比分", "单局单挑：只算下一局，打完自动停用",
        "公平系数投票", "严格 >2/3 赞成生效",
        "1.00× ~ 5.00× 精确百分位系数调整", "房主自动赞成 · 非房主当事人自动回避",
        "04 / 第1局实测", "赛后秒抓精准伤害 · 双层占比条 + 三禁海克斯 + 本局算分",
        "双层占比对比", "3F 石页单人双倍反超胜出",
        "4F 炫神原始 66,417 最高 · C组 94,418", "3F 石页 66,351 ×2 = 132,702 (25.3%→40.3%)",
        "三禁海克斯检出", "1F 迷离之道高亮「小丑学院」",
        "自动识别俯冲轰炸 / 小丑学院 / 鲨鱼诱饵", "每行点「×路人」可一键排除或恢复路人",
        "本局牧场自动记分", "C 组向 B 组每人记 1 鸡",
        "每局自动累入总榜，散场统一清分", "无需手抄伤害表，连打多局不漏记",
        "05 / 多局回看", "第 2 局 119,749 领跑 · 切局器回看多局与路人排除/恢复",
        "多局切局器", "第 2 / 3 局随时翻看明细",
        "1F 迷离之道 (无极剑圣) 29/14/22", "A 组 133,940 拿下第 2 局 · 支持 ←/→ 切局",
        "原地重算 & 路人管理", "不干扰实时大厅状态",
        "赛后可原地切换 212 / 2+2 / 各自为战重算", "一键排除/恢复路人 · 自动剔除 3 分钟重开局",
        "06 / 桌面总榜", "今晚总榜与牧场算分 · 分/鸡/羊/牛切换 + Bitmask DP 两步清分",
        "3 局自动汇总 · 一键切分/鸡/羊/牛 · Bitmask DP 两步清分 100% 平衡",
        "07 / 智能补导", "近 40 局按桌一键导入 · 多账号强隔离与只读离线清分",
        "近 40 局智能分桌", "忘了提前开助手也能一键补导",
        "按局间间隔与同玩车友自动拆分成桌", "一键导入整桌，同日换桌绝不串桌",
        "按账号强隔离", "换小号不串数据 · 备注本机共享",
        "不同登录账号独立目录保存历史存档", "好友/主播自定义备注跨小号本机共享",
        "离线只读清分", "关掉游戏客户端也能慢慢核对",
        "退出 LOL 自动进入只读离线清分视图", "安全复制清分清单，不误改今晚历史记录",
        "08 / HUD与更新", "置顶无边框 HUD 悬浮窗 · 暗/浅双主题 · 管理抽屉与热更新",
        "无边框游戏内置顶悬浮窗 (1F-5F)",
        "游戏设「无边框」即可角落置顶看楼层",
        "暖炭灰暗色 / 暖羊皮纸浅色一键切换",
        "管理抽屉绑云端房号 · SHA-256 校验一键热更新",
        "09 / 网页联机", "hd.thewzy.com 一键开桌 → 扫码同看 → 零点击同步 1F-5F",
        "步骤 1：打开 hd.thewzy.com 选「212 牧场伤害桌」一键开桌",
        "步骤 2：6 位房号 + 双二维码，手机电脑免安装扫码同看/观战",
        "步骤 3：房号填入桌面端，5 人昵称与 1F-5F 楼层零点击同步上桌",
        "10 / 网页结算", "赛后自动推送核对 · 鸡羊牛牧场清分 · 趣味数值互动玩法",
        "赛后自动弹出核对：1F-5F 伤害与 3F B组×2 一键确认入表",
        "牧场视图 鸡/羊/牛 · Bitmask DP 两步清分 · 支持中途提前清分",
        "趣味数值互动玩法：5 位数伤害凑十 (21111) · 末三位比拼 · 随机分池",
        "海克斯大乱斗 · 牧场算分 & 桌面助手 v2.5.3",
        "免费开源 · 桌面端 + 网页端双端联动 · 严格本地只读 · 纯虚拟趣味统计",
        "9.25 MB", "单文件免安装 · 双击即用",
        "本地只读", "纯虚拟统计 · 零侵入干扰",
        "MIT 开源", "免费使用 · 内置自动热更新",
        "在线网页端 & 官网高速直连：https://hd.thewzy.com",
        "GitHub 开源仓库：github.com/ekko030120/hex-aram-ledger",
        "国内免梯加速镜像：gh-proxy.com / ghfast.top（直达链接见简介与置顶）",
        "点赞 · 投币 · 收藏   支持免费开源海斗工具！",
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

    rects_path = SHOTS_DIR / "spotlight_rects.json"
    dom_rects: dict[str, list[float]] = (
        json.loads(rects_path.read_text(encoding="utf-8")) if rects_path.is_file() else {}
    )

    def get_rect(key: str, fallback: tuple[float, float, float, float]) -> tuple[float, float, float, float]:
        r = dom_rects.get(key)
        if r and len(r) == 4:
            return (float(r[0]), float(r[1]), float(r[2]), float(r[3]))
        return fallback

    win_disc, _ = make_framed_window(SHOTS_DIR / "00_desktop_disclaimer.png", 1090, border_rgba=(229, 185, 92, 175))
    win_l1, _ = make_framed_window(SHOTS_DIR / "01_lobby_1p.png", 1090)
    win_l3, _ = make_framed_window(SHOTS_DIR / "02_lobby_3p.png", 1090)
    win_l5, _ = make_framed_window(SHOTS_DIR / "03_lobby_5p.png", 1090)
    win_cs, _ = make_framed_window(SHOTS_DIR / "04_champselect_212.png", 1095, border_rgba=(91, 185, 140, 175))
    win_hv, _ = make_framed_window(SHOTS_DIR / "04b_hooks_vote.png", 748, border_rgba=(217, 119, 87, 175))
    win_r1, _ = make_framed_window(SHOTS_DIR / "05_settle_r1.png", 830, border_rgba=(217, 119, 87, 165))
    win_r2, _ = make_framed_window(SHOTS_DIR / "06_settle_r2.png", 830, border_rgba=(217, 119, 87, 165))
    win_lb, _ = make_framed_window(SHOTS_DIR / "07_leaderboard_ledger.png", 985, border_rgba=(229, 185, 92, 168))
    win_rm, _ = make_framed_window(SHOTS_DIR / "07b_recent_tables_modal.png", 965, border_rgba=(91, 185, 140, 175))
    win_light, _ = make_framed_window(SHOTS_DIR / "13_light_theme_vote.png", 1010, border_rgba=(201, 100, 66, 160))
    win_manage, _ = make_framed_window(SHOTS_DIR / "14_manage_drawer.png", 965, border_rgba=(229, 185, 92, 175))
    win_hud, _ = make_framed_window(SHOTS_DIR / "12_hud_champselect.png", 480, radius=18, border_rgba=(91, 185, 140, 185))
    win_wlobby, _ = make_framed_window(SHOTS_DIR / "08a_web_lobby_templates.png", 1110, border_rgba=(229, 185, 92, 170))
    win_qr, _ = make_framed_window(SHOTS_DIR / "08_web_room_qr.png", 1110, border_rgba=(91, 185, 140, 165))
    win_wsync, _ = make_framed_window(SHOTS_DIR / "09_web_212_floor_sync.png", 1065, border_rgba=(229, 185, 92, 170))
    win_wimp, _ = make_framed_window(SHOTS_DIR / "10b_web_auto_import_table.png", 1065, border_rgba=(91, 185, 140, 170))
    win_wranch, _ = make_framed_window(SHOTS_DIR / "11_web_ranch_settlement.png", 1020, border_rgba=(229, 185, 92, 175))
    win_wtool, _ = make_framed_window(SHOTS_DIR / "15_web_toolkit_sandbox.png", 1020, border_rgba=(217, 119, 87, 175))

    build_cover(studio, emblem, win_cs, win_lb)

    rng = np.random.default_rng(2532)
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

    win_cy = 556       # Centered windows WITH top step pill (leaves clear gap below pill y=94..136 and above subtitle y=978)
    win_cy_split = 532 # Split left/right windows WITHOUT top step pill
    pill_y = 96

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
            segs = sc.get("segments", [])

            frame = studio_rgb.copy()
            draw_embers(frame, t, particles)

            if sid == "intro":
                blit(frame, intro_ghost, (W - intro_ghost.width) // 2, 130)
                ep = ease_out_cubic(min(1.0, p / 0.16))
                blit(frame, emblem.resize((96, 96), Image.Resampling.LANCZOS), (W - 96) // 2, 74 + int((1 - ep) * 22))
                draw = ImageDraw.Draw(frame, "RGBA")
                draw_centered_text(draw, W // 2, 192 + int((1 - ep) * 18), "海克斯大乱斗 · 牧场算分 & 伤害统计助手", F_HERO, (*C_TEXT, int(255 * ep)))
                draw_centered_text(draw, W // 2, 266 + int((1 - ep) * 14), "v2.5.3 免费开源 · 桌面端 + 网页端双端联动全功能上手指南", load_font(29, True), (*C_ACCENT_BRIGHT, int(255 * ep)))

                cards = [
                    ("Windows 桌面端", "9.25 MB 免安装 · 双击即用", ["本地只读接口 · 自动抓伤害与 1F-5F", "212 / 2+2 / 各自为战 / 十人自定义全支持"], C_OK, C_OK_BRIGHT),
                    ("网页端多桌联机", "hd.thewzy.com 扫码同看", ["手机电脑免安装 · 6 位房号零点击同步", "鸡羊牛牧场计数 · 伤害凑十趣味玩法"], C_ACCENT, C_ACCENT_BRIGHT),
                    ("案例演示声明", "炫神 / 石页 / 迷离之道 / 冰块哥 / 酱油瓶", ["5 位虚拟主播名 + 真实大乱斗伤害数据", "纯虚拟趣味统计 · MIT 协议开源免费"], C_GOLD, C_GOLD_BRIGHT),
                ]
                cw, ch, gap = 540, 195, 32
                sx = (W - (cw * 3 + gap * 2)) // 2
                for ci, (tg, tt, lns, ac, ab) in enumerate(cards):
                    cp = ease_out_cubic(min(1.0, max(0.0, (p - (0.12 + ci * 0.11)) / 0.16)))
                    draw_info_card(frame, sx + ci * (cw + gap), 382 + int((1 - cp) * 26), cw, ch, tg, tt, lns, cp, ac, ab)

            elif sid == "start_lobby":
                draw_header_ribbon(frame, "01 / 桌面上手", "首次使用声明确认 · 大厅实时人数自动检测", p, C_OK, C_OK_BRIGHT)
                t_c1 = segs[1]["start"] if len(segs) >= 4 else sc["start"] + dur * 0.30
                t_c2 = segs[2]["start"] + (segs[2]["end"] - segs[2]["start"]) * 0.52 if len(segs) >= 4 else sc["start"] + dur * 0.56
                t_c3 = segs[3]["start"] if len(segs) >= 4 else sc["start"] + dur * 0.76
                if t < t_c1:
                    lp = (t - sc["start"]) / max(0.001, t_c1 - sc["start"])
                    ep = ease_out_cubic(min(1.0, lp / 0.22))
                    paste_scaled_centered(frame, win_disc, W // 2, win_cy + int((1 - ep) * 18), scale=0.97 + 0.03 * ep)
                    draw_pill(frame, W // 2, pill_y, "步骤 1：双击启动 → 确认本地只读与纯虚拟统计使用须知", F_BADGE, bg=(184, 134, 42, int(244 * ep)), fg=(255, 252, 240, int(255 * ep)), pad_x=22, pad_y=7, centered=True)
                elif t < t_c2:
                    lp = (t - t_c1) / max(0.001, t_c2 - t_c1)
                    ep = ease_out_cubic(min(1.0, lp / 0.22))
                    paste_scaled_centered(frame, win_l1, W // 2, win_cy + int((1 - ep) * 14), scale=0.98 + 0.02 * ep)
                    draw_pill(frame, W // 2, pill_y, "步骤 2 · 当前 1 人：单排防污染门禁自动开启", F_BADGE, bg=(42, 138, 96, int(242 * ep)), fg=(255, 255, 255, int(255 * ep)), pad_x=22, pad_y=7, centered=True)
                elif t < t_c3:
                    lp = (t - t_c2) / max(0.001, t_c3 - t_c2)
                    ep = ease_out_cubic(min(1.0, lp / 0.28))
                    paste_scaled_centered(frame, win_l3, W // 2, win_cy + int((1 - ep) * 14), scale=0.98 + 0.02 * ep)
                    draw_pill(frame, W // 2, pill_y, "当前 3 人：自动切换各自为战，零手填名单", F_BADGE, bg=(217, 119, 87, int(242 * ep)), fg=(255, 255, 255, int(255 * ep)), pad_x=22, pad_y=7, centered=True)
                else:
                    lp = (t - t_c3) / max(0.001, sc["end"] - t_c3)
                    ep = ease_out_cubic(min(1.0, lp / 0.24))
                    paste_scaled_centered(frame, win_l5, W // 2, win_cy + int((1 - ep) * 14), scale=0.98 + 0.02 * ep)
                    draw_pill(frame, W // 2, pill_y, "当前 5 人：自动切回 212 分组就绪", F_BADGE, bg=(184, 134, 42, int(244 * ep)), fg=(255, 252, 240, int(255 * ep)), pad_x=22, pad_y=7, centered=True)

            elif sid == "auto212_modes":
                draw_header_ribbon(frame, "02 / 自动212", "进对局自动识别 1F-5F 楼层（含局中自举）· 模式切换与备注", p, C_OK, C_OK_BRIGHT)
                ep = ease_out_cubic(min(1.0, p / 0.14))
                img_box = paste_scaled_centered(frame, win_cs, W // 2, win_cy + int((1 - ep) * 18), scale=0.97 + 0.03 * ep + 0.008 * p)
                t_modes = segs[2]["start"] if len(segs) >= 3 else sc["start"] + dur * 0.50
                if t < t_modes:
                    sa = min(1.0, max(0.0, (t - sc["start"] - 0.35) / 0.45)) * min(1.0, max(0.0, (t_modes - t) / 0.25))
                    draw_spotlight_box(frame, spot_from_norm(img_box, get_rect("cs_floors", (0.043, 0.376, 0.957, 0.559))), t, sa, C_OK, C_OK_BRIGHT)
                    draw_pill(frame, W // 2, pill_y, "选人或局中启动均自动锁 1F-5F · A组(1-2楼) / B组(3楼×2) / C组(4-5楼)", F_BADGE, bg=(42, 138, 96, int(242 * max(ep, sa))), fg=(255, 255, 255, int(255 * max(ep, sa))), pad_x=22, pad_y=7, centered=True)
                else:
                    sa = min(1.0, max(0.0, (t - t_modes) / 0.35))
                    draw_spotlight_box(frame, spot_from_norm(img_box, get_rect("cs_modes", (0.217, 0.093, 0.463, 0.154))), t, sa, C_GOLD, C_GOLD_BRIGHT)
                    draw_spotlight_box(frame, spot_from_norm(img_box, get_rect("cs_groups", (0.043, 0.556, 0.957, 0.957))), t, sa, C_ACCENT, C_ACCENT_BRIGHT)
                    draw_pill(frame, W // 2, pill_y, "顶部一键切换 212 / 2+2 / 各自为战 / 十人自定义 · 点小铅笔写主播备注", F_BADGE, bg=(184, 134, 42, int(244 * sa)), fg=(255, 252, 240, int(255 * sa)), pad_x=22, pad_y=7, centered=True)

            elif sid == "hooks_vote":
                draw_header_ribbon(frame, "03 / 把挂与投票", "独立 1v1 持续把挂与单局单挑 · 系数投票严格 >2/3 生效", p, C_ACCENT, C_ACCENT_BRIGHT)
                ep = ease_out_cubic(min(1.0, p / 0.14))
                img_box = paste_scaled_centered(frame, win_hv, 535, win_cy_split + int((1 - ep) * 18), scale=0.97 + 0.03 * ep)
                t_vote = segs[2]["start"] if len(segs) >= 3 else sc["start"] + dur * 0.52
                if t < t_vote:
                    sa = min(1.0, max(0.0, (t - sc["start"] - 0.35) / 0.45)) * min(1.0, max(0.0, (t_vote - t) / 0.25))
                    draw_spotlight_box(frame, spot_from_norm(img_box, get_rect("hv_hooks", (0.043, 0.532, 0.957, 0.736))), t, sa, C_ACCENT, C_ACCENT_BRIGHT)
                else:
                    sa = min(1.0, max(0.0, (t - t_vote) / 0.35))
                    draw_spotlight_box(frame, spot_from_norm(img_box, get_rect("hv_vote", (0.043, 0.851, 0.957, 0.996))), t, sa, C_OK, C_OK_BRIGHT)

                rx = 1015
                draw_info_card(frame, rx, 225, 810, 215, "持续把挂 & 单局单挑", "任意几比几伤害比透明列式", ["持续把挂：每局自动结算并累计今晚比分", "单局单挑：只算下一局，打完自动停用"], ease_out_cubic(min(1.0, max(0.0, (p - 0.08) / 0.14))), C_ACCENT, C_ACCENT_BRIGHT)
                cp2 = ease_out_cubic(min(1.0, max(0.0, (t - (t_vote - 0.4)) / 0.6)))
                draw_info_card(frame, rx, 480, 810, 215, "公平系数投票", "严格 >2/3 赞成生效", ["1.00× ~ 5.00× 精确百分位系数调整", "房主自动赞成 · 非房主当事人自动回避"], cp2, C_OK, C_OK_BRIGHT)

            elif sid == "demo_r1":
                draw_header_ribbon(frame, "04 / 第1局实测", "赛后秒抓精准伤害 · 双层占比条 + 三禁海克斯 + 本局算分", p, C_ACCENT, C_ACCENT_BRIGHT)
                ep = ease_out_cubic(min(1.0, p / 0.14))
                img_box = paste_scaled_centered(frame, win_r1, 555, win_cy_split + int((1 - ep) * 18), scale=0.97 + 0.03 * ep)
                t_aug = segs[3]["start"] if len(segs) >= 4 else sc["start"] + dur * 0.55
                t_led = segs[3]["start"] + (segs[3]["end"] - segs[3]["start"]) * 0.52 if len(segs) >= 4 else sc["start"] + dur * 0.78
                if t < t_aug:
                    sa = min(1.0, max(0.0, (t - sc["start"] - 0.40) / 0.45)) * min(1.0, max(0.0, (t_aug - t) / 0.25))
                    draw_spotlight_box(frame, spot_from_norm(img_box, get_rect("r1_winner", (0.040, 0.292, 0.960, 0.538))), t, sa, C_ACCENT, C_ACCENT_BRIGHT)
                elif t < t_led:
                    sa = min(1.0, max(0.0, (t - t_aug) / 0.28)) * min(1.0, max(0.0, (t_led - t) / 0.25))
                    draw_spotlight_box(frame, spot_from_norm(img_box, get_rect("r1_banned_aug", (0.062, 0.638, 0.466, 0.692))), t, sa, C_OK, C_OK_BRIGHT)
                else:
                    sa = min(1.0, max(0.0, (t - t_led) / 0.28))
                    draw_spotlight_box(frame, spot_from_norm(img_box, get_rect("r1_ledger", (0.040, 0.855, 0.960, 0.985))), t, sa, C_GOLD, C_GOLD_BRIGHT)

                rx = 1055
                draw_info_card(frame, rx, 180, 775, 178, "双层占比对比", "3F 石页单人双倍反超胜出", ["4F 炫神原始 66,417 最高 · C组 94,418", "3F 石页 66,351 ×2 = 132,702 (25.3%→40.3%)"], ease_out_cubic(min(1.0, max(0.0, (p - 0.06) / 0.14))), C_ACCENT, C_ACCENT_BRIGHT)
                draw_info_card(frame, rx, 382, 775, 178, "三禁海克斯检出", "1F 迷离之道高亮「小丑学院」", ["自动识别俯冲轰炸 / 小丑学院 / 鲨鱼诱饵", "每行点「×路人」可一键排除或恢复路人"], ease_out_cubic(min(1.0, max(0.0, (t - (t_aug - 0.4)) / 0.55))), C_OK, C_OK_BRIGHT)
                draw_info_card(frame, rx, 584, 775, 180, "本局牧场自动记分", "C 组向 B 组每人记 1 鸡", ["每局自动累入总榜，散场统一清分", "无需手抄伤害表，连打多局不漏记"], ease_out_cubic(min(1.0, max(0.0, (t - (t_led - 0.35)) / 0.55))), C_GOLD, C_GOLD_BRIGHT)

            elif sid == "demo_r2":
                draw_header_ribbon(frame, "05 / 多局回看", "第 2 局 119,749 领跑 · 切局器回看多局与路人排除/恢复", p, C_ACCENT, C_ACCENT_BRIGHT)
                ep = ease_out_cubic(min(1.0, p / 0.15))
                img_box = paste_scaled_centered(frame, win_r2, 555, win_cy_split + int((1 - ep) * 18), scale=0.97 + 0.03 * ep)
                if p > 0.12:
                    sa = min(1.0, (p - 0.12) / 0.10)
                    draw_spotlight_box(frame, spot_from_norm(img_box, get_rect("r2_switcher", (0.226, 0.068, 0.368, 0.105))), t, sa, C_GOLD, C_GOLD_BRIGHT)
                    draw_spotlight_box(frame, spot_from_norm(img_box, get_rect("r2_winner_group", (0.040, 0.412, 0.960, 0.548))), t, sa, C_ACCENT, C_ACCENT_BRIGHT)

                rx = 1055
                draw_info_card(frame, rx, 235, 775, 200, "多局切局器", "第 2 / 3 局随时翻看明细", ["1F 迷离之道 (无极剑圣) 29/14/22", "A 组 133,940 拿下第 2 局 · 支持 ←/→ 切局"], ease_out_cubic(min(1.0, max(0.0, (p - 0.08) / 0.16))), C_ACCENT, C_ACCENT_BRIGHT)
                draw_info_card(frame, rx, 470, 775, 200, "原地重算 & 路人管理", "不干扰实时大厅状态", ["赛后可原地切换 212 / 2+2 / 各自为战重算", "一键排除/恢复路人 · 自动剔除 3 分钟重开局"], ease_out_cubic(min(1.0, max(0.0, (p - 0.36) / 0.16))), C_OK, C_OK_BRIGHT)

            elif sid == "desktop_ledger":
                draw_header_ribbon(frame, "06 / 桌面总榜", "今晚总榜与牧场算分 · 分/鸡/羊/牛切换 + Bitmask DP 两步清分", p, C_GOLD, C_GOLD_BRIGHT)
                ep = ease_out_cubic(min(1.0, p / 0.14))
                img_box = paste_scaled_centered(frame, win_lb, W // 2, win_cy + int((1 - ep) * 18), scale=0.97 + 0.03 * ep + 0.008 * p)
                if p > 0.14:
                    sa = min(1.0, (p - 0.14) / 0.10)
                    draw_spotlight_box(frame, spot_from_norm(img_box, get_rect("lb_ledger", (0.043, 0.273, 0.957, 0.632))), t, sa, C_GOLD, C_GOLD_BRIGHT)
                    draw_pill(frame, W // 2, pill_y, "3 局自动汇总 · 一键切分/鸡/羊/牛 · Bitmask DP 两步清分 100% 平衡", F_BADGE, bg=(184, 134, 42, int(244 * sa)), fg=(255, 252, 240, int(255 * sa)), pad_x=24, pad_y=7, centered=True)

            elif sid == "recent_accounts":
                draw_header_ribbon(frame, "07 / 智能补导", "近 40 局按桌一键导入 · 多账号强隔离与只读离线清分", p, C_OK, C_OK_BRIGHT)
                ep = ease_out_cubic(min(1.0, p / 0.14))
                img_box = paste_scaled_centered(frame, win_rm, 600, win_cy_split + int((1 - ep) * 18), scale=0.97 + 0.03 * ep)
                if p > 0.14:
                    sa = min(1.0, (p - 0.14) / 0.10)
                    draw_spotlight_box(frame, spot_from_norm(img_box, get_rect("rm_table", (0.210, 0.297, 0.788, 0.803))), t, sa, C_OK, C_OK_BRIGHT)

                rx = 1155
                draw_info_card(frame, rx, 180, 680, 178, "近 40 局智能分桌", "忘了提前开助手也能一键补导", ["按局间间隔与同玩车友自动拆分成桌", "一键导入整桌，同日换桌绝不串桌"], ease_out_cubic(min(1.0, max(0.0, (p - 0.06) / 0.14))), C_OK, C_OK_BRIGHT)
                draw_info_card(frame, rx, 382, 680, 178, "按账号强隔离", "换小号不串数据 · 备注本机共享", ["不同登录账号独立目录保存历史存档", "好友/主播自定义备注跨小号本机共享"], ease_out_cubic(min(1.0, max(0.0, (p - 0.30) / 0.14))), C_ACCENT, C_ACCENT_BRIGHT)
                draw_info_card(frame, rx, 584, 680, 178, "离线只读清分", "关掉游戏客户端也能慢慢核对", ["退出 LOL 自动进入只读离线清分视图", "安全复制清分清单，不误改今晚历史记录"], ease_out_cubic(min(1.0, max(0.0, (p - 0.56) / 0.14))), C_GOLD, C_GOLD_BRIGHT)

            elif sid == "hud_theme_update":
                draw_header_ribbon(frame, "08 / HUD与更新", "置顶无边框 HUD 悬浮窗 · 暗/浅双主题 · 管理抽屉与热更新", p, C_ACCENT, C_ACCENT_BRIGHT)
                ep = ease_out_cubic(min(1.0, p / 0.14))
                t_manage = segs[3]["start"] if len(segs) >= 4 else sc["start"] + dur * 0.56
                if t < t_manage:
                    paste_scaled_centered(frame, win_light, 630, win_cy_split + int((1 - ep) * 18), scale=0.96)
                else:
                    lp = (t - t_manage) / max(0.001, sc["end"] - t_manage)
                    ep2 = ease_out_cubic(min(1.0, lp / 0.22))
                    img_m = paste_scaled_centered(frame, win_manage, 630, win_cy_split + int((1 - ep2) * 16), scale=0.97 + 0.03 * ep2)
                    if lp > 0.14:
                        sa = min(1.0, (lp - 0.14) / 0.16)
                        draw_spotlight_box(frame, spot_from_norm(img_m, get_rect("manage_sync_upd", (0.646, 0.106, 0.989, 0.656))), t, sa, C_GOLD, C_GOLD_BRIGHT)

                hp = ease_out_cubic(min(1.0, max(0.0, (p - 0.08) / 0.16)))
                hud_cx = 1525 + int((1 - hp) * 110)
                hud_cy = 392 + int(math.sin(t * 2.5) * 6)
                paste_scaled_centered(frame, win_hud, hud_cx, hud_cy, scale=1.0)
                draw_pill(frame, hud_cx, hud_cy - 226, "无边框游戏内置顶悬浮窗 (1F-5F)", F_BADGE, bg=(42, 138, 96, int(242 * hp)), fg=(255, 255, 255, int(255 * hp)), pad_x=20, pad_y=7, centered=True)

                chips = [
                    "游戏设「无边框」即可角落置顶看楼层",
                    "暖炭灰暗色 / 暖羊皮纸浅色一键切换",
                    "管理抽屉绑云端房号 · SHA-256 校验一键热更新",
                ]
                cy_c = 636
                for idx_c, txt_c in enumerate(chips):
                    cp = ease_out_cubic(min(1.0, max(0.0, (p - (0.18 + idx_c * 0.14)) / 0.16)))
                    if cp > 0.02:
                        draw_pill(frame, hud_cx, cy_c + int((1 - cp) * 16), txt_c, F_SMALL, bg=(36, 36, 34, int(242 * cp)), fg=(244, 242, 236, int(255 * cp)), border=(217, 119, 87, int(178 * cp)), pad_x=20, pad_y=10, centered=True)
                    cy_c += 60

            elif sid == "web_sync":
                draw_header_ribbon(frame, "09 / 网页联机", "hd.thewzy.com 一键开桌 → 扫码同看 → 零点击同步 1F-5F", p, C_OK, C_OK_BRIGHT)
                t_qr = segs[2]["start"] if len(segs) >= 4 else sc["start"] + dur * 0.34
                t_sync = segs[3]["start"] if len(segs) >= 4 else sc["start"] + dur * 0.64
                if t < t_qr:
                    lp = (t - sc["start"]) / max(0.001, t_qr - sc["start"])
                    ep = ease_out_cubic(min(1.0, lp / 0.22))
                    img_box = paste_scaled_centered(frame, win_wlobby, W // 2, win_cy + int((1 - ep) * 16), scale=0.97 + 0.03 * ep)
                    if lp > 0.22:
                        sa = min(1.0, (lp - 0.22) / 0.16)
                        draw_spotlight_box(frame, spot_from_norm(img_box, get_rect("web_create_table", (0.098, 0.512, 0.564, 0.772))), t, sa, C_GOLD, C_GOLD_BRIGHT)
                    draw_pill(frame, W // 2, pill_y, "步骤 1：打开 hd.thewzy.com 选「212 牧场伤害桌」一键开桌", F_BADGE, bg=(184, 134, 42, int(244 * ep)), fg=(255, 252, 240, int(255 * ep)), pad_x=22, pad_y=7, centered=True)
                elif t < t_sync:
                    lp = (t - t_qr) / max(0.001, t_sync - t_qr)
                    ep = ease_out_cubic(min(1.0, lp / 0.22))
                    paste_scaled_centered(frame, win_qr, W // 2, win_cy + int((1 - ep) * 16), scale=0.97 + 0.03 * ep)
                    draw_pill(frame, W // 2, pill_y, "步骤 2：6 位房号 + 双二维码，手机电脑免安装扫码同看/观战", F_BADGE, bg=(42, 138, 96, int(242 * ep)), fg=(255, 255, 255, int(255 * ep)), pad_x=22, pad_y=7, centered=True)
                else:
                    lp = (t - t_sync) / max(0.001, sc["end"] - t_sync)
                    ep = ease_out_cubic(min(1.0, lp / 0.20))
                    img_box = paste_scaled_centered(frame, win_wsync, W // 2, win_cy + int((1 - ep) * 16), scale=0.97 + 0.03 * ep + 0.008 * lp)
                    if lp > 0.16:
                        sa = min(1.0, (lp - 0.16) / 0.14)
                        draw_spotlight_box(frame, spot_from_norm(img_box, get_rect("web_sync_strip", (0.098, 0.192, 0.902, 0.392))), t, sa, C_OK, C_OK_BRIGHT)
                    draw_pill(frame, W // 2, pill_y, "步骤 3：房号填入桌面端，5 人昵称与 1F-5F 楼层零点击同步上桌", F_BADGE, bg=(184, 134, 42, int(244 * ep)), fg=(255, 252, 240, int(255 * ep)), pad_x=22, pad_y=7, centered=True)

            elif sid == "web_ranch":
                draw_header_ribbon(frame, "10 / 网页结算", "赛后自动推送核对 · 鸡羊牛牧场清分 · 趣味数值互动玩法", p, C_GOLD, C_GOLD_BRIGHT)
                t_ranch = segs[1]["start"] if len(segs) >= 4 else sc["start"] + dur * 0.30
                t_tool = segs[3]["start"] if len(segs) >= 4 else sc["start"] + dur * 0.70
                if t < t_ranch:
                    lp = (t - sc["start"]) / max(0.001, t_ranch - sc["start"])
                    ep = ease_out_cubic(min(1.0, lp / 0.22))
                    img_box = paste_scaled_centered(frame, win_wimp, W // 2, win_cy + int((1 - ep) * 16), scale=0.97 + 0.03 * ep)
                    if lp > 0.18:
                        sa = min(1.0, (lp - 0.18) / 0.14)
                        draw_spotlight_box(frame, spot_from_norm(img_box, get_rect("web_import_table", (0.099, 0.480, 0.901, 0.933))), t, sa, C_OK, C_OK_BRIGHT)
                    draw_pill(frame, W // 2, pill_y, "赛后自动弹出核对：1F-5F 伤害与 3F B组×2 一键确认入表", F_BADGE, bg=(42, 138, 96, int(242 * ep)), fg=(255, 255, 255, int(255 * ep)), pad_x=22, pad_y=7, centered=True)
                elif t < t_tool:
                    lp = (t - t_ranch) / max(0.001, t_tool - t_ranch)
                    ep = ease_out_cubic(min(1.0, lp / 0.20))
                    img_box = paste_scaled_centered(frame, win_wranch, W // 2, win_cy + int((1 - ep) * 16), scale=0.97 + 0.03 * ep + 0.008 * lp)
                    if lp > 0.14:
                        sa = min(1.0, (lp - 0.14) / 0.14)
                        draw_spotlight_box(frame, spot_from_norm(img_box, get_rect("web_ranch_dp", (0.098, 0.394, 0.902, 0.623))), t, sa, C_GOLD, C_GOLD_BRIGHT)
                    draw_pill(frame, W // 2, pill_y, "牧场视图 鸡/羊/牛 · Bitmask DP 两步清分 · 支持中途提前清分", F_BADGE, bg=(184, 134, 42, int(244 * ep)), fg=(255, 252, 240, int(255 * ep)), pad_x=22, pad_y=7, centered=True)
                else:
                    lp = (t - t_tool) / max(0.001, sc["end"] - t_tool)
                    ep = ease_out_cubic(min(1.0, lp / 0.22))
                    img_box = paste_scaled_centered(frame, win_wtool, W // 2, win_cy + int((1 - ep) * 16), scale=0.97 + 0.03 * ep)
                    if lp > 0.16:
                        sa = min(1.0, (lp - 0.16) / 0.14)
                        draw_spotlight_box(frame, spot_from_norm(img_box, get_rect("web_toolkit_main", (0.098, 0.179, 0.902, 0.736))), t, sa, C_ACCENT, C_ACCENT_BRIGHT)
                    draw_pill(frame, W // 2, pill_y, "趣味数值互动玩法：5 位数伤害凑十 (21111) · 末三位比拼 · 随机分池", F_BADGE, bg=(217, 119, 87, int(244 * ep)), fg=(255, 255, 255, int(255 * ep)), pad_x=22, pad_y=7, centered=True)

            elif sid == "outro":
                ep = ease_out_cubic(min(1.0, p / 0.16))
                blit(frame, emblem.resize((92, 92), Image.Resampling.LANCZOS), (W - 92) // 2, 58 + int((1 - ep) * 20))
                draw = ImageDraw.Draw(frame, "RGBA")
                draw_centered_text(draw, W // 2, 168 + int((1 - ep) * 16), "海克斯大乱斗 · 牧场算分 & 桌面助手 v2.5.3", F_HERO, (*C_TEXT, int(255 * ep)))
                draw_centered_text(draw, W // 2, 240 + int((1 - ep) * 14), "免费开源 · 桌面端 + 网页端双端联动 · 严格本地只读 · 纯虚拟趣味统计", load_font(27, True), (*C_TEXT_SEC, int(255 * ep)))

                cards = [
                    ("9.25 MB", "单文件免安装 · 双击即用"),
                    ("本地只读", "纯虚拟统计 · 零侵入干扰"),
                    ("MIT 开源", "免费使用 · 内置自动热更新"),
                ]
                cw, ch, gap = 390, 130, 34
                sx = (W - (cw * 3 + gap * 2)) // 2
                for ci, (bv, dv) in enumerate(cards):
                    cp = ease_out_cubic(min(1.0, max(0.0, (p - (0.10 + ci * 0.08)) / 0.16)))
                    if cp > 0.02:
                        ov = Image.new("RGBA", (cw + 4, ch + 4), (0, 0, 0, 0))
                        od = ImageDraw.Draw(ov)
                        od.rounded_rectangle([1, 1, cw + 1, ch + 1], radius=20, fill=(42, 41, 38, int(236 * cp)), outline=(217, 119, 87, int(160 * cp)), width=2)
                        draw_centered_text(od, cw // 2, 20, bv, F_KPI, (*C_ACCENT_BRIGHT, int(255 * cp)))
                        draw_centered_text(od, cw // 2, 82, dv, F_BADGE, (*C_TEXT_SEC, int(255 * cp)))
                        blit(frame, ov, sx + ci * (cw + gap), 312 + int((1 - cp) * 20))

                up = ease_out_cubic(min(1.0, max(0.0, (p - 0.24) / 0.18)))
                if up > 0.02:
                    draw_pill(frame, W // 2, 480 + int((1 - up) * 16), "在线网页端 & 官网高速直连：https://hd.thewzy.com", F_URL, bg=(36, 36, 34, int(244 * up)), fg=(246, 244, 238, int(255 * up)), border=(91, 185, 140, int(195 * up)), pad_x=32, pad_y=11, centered=True)
                    draw_pill(frame, W // 2, 550 + int((1 - up) * 16), "GitHub 开源仓库：github.com/ekko030120/hex-aram-ledger", F_URL, bg=(36, 36, 34, int(244 * up)), fg=(245, 222, 170, int(255 * up)), border=(229, 185, 92, int(185 * up)), pad_x=30, pad_y=11, centered=True)
                    draw_pill(frame, W // 2, 620 + int((1 - up) * 16), "国内免梯加速镜像：gh-proxy.com / ghfast.top（直达链接见简介与置顶）", F_BADGE, bg=(36, 36, 34, int(244 * up)), fg=(214, 210, 200, int(255 * up)), border=(217, 119, 87, int(175 * up)), pad_x=28, pad_y=10, centered=True)
                    draw_pill(frame, W // 2, 700 + int((1 - up) * 16), "点赞 · 投币 · 收藏   支持免费开源海斗工具！", load_font(29, True), bg=(217, 119, 87, int(244 * up)), fg=(255, 255, 255, int(255 * up)), pad_x=40, pad_y=14, centered=True)

            cap_txt, cap_alpha = active_caption(sc, t)
            draw_subtitle(frame, cap_txt, cap_alpha)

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

#!/usr/bin/env python3
"""
Render a polished 1080p Bilibili promotional video (promo/hex-aram-promo.mp4)
and a high-CTR 1920x1080 Bilibili cover (promo/bilibili-cover.png) showcasing BOTH:
  - The 3-tab Windows desktop auto-damage assistant (HexAramAssistant.exe, 7.8 MB), AND
  - The Web Hex ARAM Ranch Ledger (鸡/羊/牛/馒头, 5-digit 伤害算牛牛 & 21111 神龙炸弹,
    跨局把挂, 中途下桌结清, Bitmask DP minimal transfers at https://hd.thewzy.com).
"""

from __future__ import annotations

import json
import math
import subprocess
from pathlib import Path

import numpy as np
from PIL import Image, ImageDraw, ImageFilter, ImageFont

PROMO_DIR = Path(__file__).resolve().parent
PROJECT_ROOT = PROMO_DIR.parent
SHOTS_DIR = PROMO_DIR / "shots"
AUDIO_DIR = PROMO_DIR / "audio"
FAVICON_PATH = PROJECT_ROOT / "assistant" / "internal" / "ui" / "favicon.png"
OUT_MP4 = PROMO_DIR / "hex-aram-promo.mp4"
OUT_COVER = PROMO_DIR / "bilibili-cover.png"

W, H = 1920, 1080
FPS = 30

# Warm Charcoal, Terracotta & Ranch Gold Brand Palette
C_BG = (26, 26, 24)
C_PANEL = (42, 41, 38)
C_TEXT = (246, 244, 238)
C_TEXT_SEC = (194, 190, 180)
C_ACCENT = (217, 119, 87)
C_ACCENT_BRIGHT = (238, 146, 114)
C_OK = (91, 185, 140)
C_GOLD = (229, 185, 92)
C_GOLD_BRIGHT = (243, 219, 166)

FONT_BOLD = r"C:\Windows\Fonts\msyhbd.ttc"
FONT_REG = r"C:\Windows\Fonts\SourceHanSansSC-Medium.ttf"
if not Path(FONT_REG).is_file():
    FONT_REG = r"C:\Windows\Fonts\msyh.ttc"


def load_font(size: int, bold: bool = True) -> ImageFont.FreeTypeFont:
    path = FONT_BOLD if bold else FONT_REG
    return ImageFont.truetype(path, size)


F_HUGE = load_font(70, True)
F_HERO = load_font(56, True)
F_TITLE = load_font(40, True)
F_SUBTITLE = load_font(30, True)
F_BADGE = load_font(22, True)
F_SMALL = load_font(20, False)
F_TAG = load_font(24, True)
F_URL = load_font(23, True)
F_KPI = load_font(44, True)


def ease_out_cubic(x: float) -> float:
    x = max(0.0, min(1.0, x))
    return 1.0 - (1.0 - x) ** 3


def ease_in_out_cubic(x: float) -> float:
    x = max(0.0, min(1.0, x))
    return 4 * x * x * x if x < 0.5 else 1 - ((-2 * x + 2) ** 3) / 2


def make_studio_base() -> Image.Image:
    """Pre-render a crisp warm-charcoal hex-grid studio backdrop with subtle vignette."""
    yy, xx = np.mgrid[0:H, 0:W].astype(np.float32)
    nx = xx / W
    ny = yy / H

    r = np.full((H, W), 24.0, dtype=np.float32)
    g = np.full((H, W), 24.0, dtype=np.float32)
    b = np.full((H, W), 22.0, dtype=np.float32)

    # Top-right terracotta studio key light
    d1 = ((nx - 0.84) / 0.55) ** 2 + ((ny - 0.14) / 0.52) ** 2
    g1 = np.exp(-d1 * 2.0)
    r += g1 * 56.0
    g += g1 * 25.0
    b += g1 * 15.0

    # Bottom-left cool emerald-slate fill light
    d2 = ((nx - 0.14) / 0.52) ** 2 + ((ny - 0.88) / 0.48) ** 2
    g2 = np.exp(-d2 * 2.2)
    r += g2 * 14.0
    g += g2 * 30.0
    b += g2 * 24.0

    # Subtle radial vignette
    dv = ((nx - 0.5) * 1.45) ** 2 + ((ny - 0.5) * 1.45) ** 2
    vig = np.clip(1.0 - dv * 0.32, 0.62, 1.0)
    rgb = np.stack([r * vig, g * vig, b * vig], axis=2)
    img = Image.fromarray(np.clip(rgb, 0, 255).astype(np.uint8), mode="RGB").convert("RGBA")

    # Subtle architectural hex-grid pattern overlay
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
            draw.polygon(pts, outline=(255, 245, 230, 10))
    img = Image.alpha_composite(img, grid)
    return img


def make_framed_window(
    shot_path: Path,
    target_w: int,
    radius: int = 22,
    border_rgba: tuple[int, int, int, int] = (217, 119, 87, 145),
    shadow_pad: int = 44,
) -> tuple[Image.Image, tuple[int, int]]:
    """Load a 2x Retina screenshot, downsample with LANCZOS, add rounded corners + border + drop shadow."""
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
        [shadow_pad, shadow_pad + 12, shadow_pad + target_w, shadow_pad + target_h + 12],
        radius=radius,
        fill=(0, 0, 0, 165),
    )
    sh = sh.filter(ImageFilter.GaussianBlur(22))
    canvas = Image.alpha_composite(canvas, sh)

    glow = Image.new("RGBA", (cw, ch), (0, 0, 0, 0))
    ImageDraw.Draw(glow).rounded_rectangle(
        [shadow_pad - 3, shadow_pad - 3, shadow_pad + target_w + 3, shadow_pad + target_h + 3],
        radius=radius + 3,
        outline=(border_rgba[0], border_rgba[1], border_rgba[2], 70),
        width=6,
    )
    glow = glow.filter(ImageFilter.GaussianBlur(10))
    canvas = Image.alpha_composite(canvas, glow)

    canvas.paste(rounded, (shadow_pad, shadow_pad), rounded)

    bd = Image.new("RGBA", (cw, ch), (0, 0, 0, 0))
    ImageDraw.Draw(bd).rounded_rectangle(
        [shadow_pad, shadow_pad, shadow_pad + target_w - 1, shadow_pad + target_h - 1],
        radius=radius,
        outline=border_rgba,
        width=2,
    )
    canvas = Image.alpha_composite(canvas, bd)
    return canvas, (target_w, target_h)


def draw_centered_text(
    draw: ImageDraw.ImageDraw,
    center_x: int,
    y: int,
    text: str,
    font: ImageFont.FreeTypeFont,
    fill: tuple[int, ...],
) -> tuple[int, int]:
    bbox = draw.textbbox((0, 0), text, font=font)
    tw, th = bbox[2] - bbox[0], bbox[3] - bbox[1]
    draw.text((center_x - tw // 2, y), text, font=font, fill=fill)
    return tw, th


def blit(dst: Image.Image, src: Image.Image, x: int, y: int) -> None:
    if src.mode != "RGBA":
        dst.paste(src, (x, y))
    else:
        dst.paste(src, (x, y), src)


def draw_pill(
    canvas: Image.Image,
    x: int,
    y: int,
    text: str,
    font: ImageFont.FreeTypeFont,
    bg: tuple[int, int, int, int],
    fg: tuple[int, int, int, int],
    border: tuple[int, int, int, int] | None = None,
    pad_x: int = 20,
    pad_y: int = 9,
    centered: bool = False,
) -> tuple[int, int]:
    tmp = ImageDraw.Draw(canvas)
    bbox = tmp.textbbox((0, 0), text, font=font)
    tw, th = bbox[2] - bbox[0], bbox[3] - bbox[1]
    pw = tw + pad_x * 2
    ph = th + pad_y * 2
    x0 = x - pw // 2 if centered else x
    y0 = y
    ov = Image.new("RGBA", (pw + 4, ph + 4), (0, 0, 0, 0))
    od = ImageDraw.Draw(ov)
    od.rounded_rectangle(
        [1, 1, pw + 1, ph + 1],
        radius=ph // 2,
        fill=bg,
        outline=border,
        width=2 if border else 0,
    )
    od.text((pad_x + 1 - bbox[0], pad_y + 1 - bbox[1]), text, font=font, fill=fg)
    blit(canvas, ov, x0 - 1, y0 - 1)
    return pw, ph


def draw_header_ribbon(
    canvas: Image.Image,
    step_tag: str,
    title: str,
    progress: float,
    accent: tuple[int, int, int] = C_ACCENT,
    accent_bright: tuple[int, int, int] = C_ACCENT_BRIGHT,
) -> None:
    """Draw a clean animated top scene label ribbon clear of the centered app window."""
    p = ease_out_cubic(min(1.0, progress / 0.14))
    y_off = int((1.0 - p) * -22)
    alpha = int(255 * p)
    if alpha <= 4:
        return

    ov = Image.new("RGBA", (W, 110), (0, 0, 0, 0))
    od = ImageDraw.Draw(ov)

    b_tag = od.textbbox((0, 0), step_tag, font=F_BADGE)
    tag_w = (b_tag[2] - b_tag[0]) + 28
    tag_h = 38
    b_tit = od.textbbox((0, 0), title, font=F_TITLE)
    tit_w = b_tit[2] - b_tit[0]
    gap = 18
    total_w = tag_w + gap + tit_w
    x0 = (W - total_w) // 2
    y_base = 34 + y_off

    od.rounded_rectangle(
        [x0, y_base + 5, x0 + tag_w, y_base + 5 + tag_h],
        radius=19,
        fill=(accent[0], accent[1], accent[2], int(44 * p)),
        outline=(accent[0], accent[1], accent[2], int(195 * p)),
        width=2,
    )
    od.text(
        (x0 + 14 - b_tag[0], y_base + 5 + (tag_h - (b_tag[3] - b_tag[1])) // 2 - b_tag[1]),
        step_tag,
        font=F_BADGE,
        fill=(accent_bright[0], accent_bright[1], accent_bright[2], alpha),
    )
    od.text(
        (x0 + tag_w + gap - b_tit[0], y_base + 2 - b_tit[1]),
        title,
        font=F_TITLE,
        fill=(246, 244, 238, alpha),
    )
    blit(canvas, ov, 0, 0)


def draw_subtitle(canvas: Image.Image, text: str, alpha_f: float) -> None:
    """Draw a sleek translucent Bilibili-safe subtitle pill at the bottom."""
    if not text or alpha_f <= 0.02:
        return
    a = max(0.0, min(1.0, alpha_f))
    ov = Image.new("RGBA", (W, 100), (0, 0, 0, 0))
    od = ImageDraw.Draw(ov)
    bbox = od.textbbox((0, 0), text, font=F_SUBTITLE)
    tw, th = bbox[2] - bbox[0], bbox[3] - bbox[1]
    pad_x, pad_y = 32, 13
    pw = tw + pad_x * 2
    ph = th + pad_y * 2
    x0 = (W - pw) // 2
    y0 = (100 - ph) // 2

    od.rounded_rectangle(
        [x0, y0, x0 + pw, y0 + ph],
        radius=ph // 2,
        fill=(18, 18, 16, int(222 * a)),
        outline=(217, 119, 87, int(135 * a)),
        width=2,
    )
    od.text(
        (x0 + pad_x - bbox[0], y0 + pad_y - bbox[1]),
        text,
        font=F_SUBTITLE,
        fill=(248, 246, 240, int(255 * a)),
    )
    blit(canvas, ov, 0, H - 108)


def draw_embers(canvas: Image.Image, t_sec: float, particles: list[tuple[float, float, float, float, int]]) -> None:
    od = ImageDraw.Draw(canvas, "RGBA")
    for x0, y0, speed, rad, kind in particles:
        y = (y0 - t_sec * speed) % (H + 60) - 30
        x = x0 + math.sin(t_sec * 0.9 + y0 * 0.01) * 18.0
        alpha = int(42 + 26 * math.sin(t_sec * 2.1 + x0 * 0.02))
        col = (217, 119, 87, alpha) if kind == 0 else (229, 185, 92, alpha // 2)
        od.ellipse([x - rad, y - rad, x + rad, y + rad], fill=col)


def draw_spotlight_box(
    canvas: Image.Image,
    rect: tuple[int, int, int, int],
    t_sec: float,
    alpha_f: float,
    label: str = "",
    color: tuple[int, int, int] = C_ACCENT,
    bright: tuple[int, int, int] = C_ACCENT_BRIGHT,
) -> None:
    if alpha_f <= 0.02:
        return
    pulse = 0.72 + 0.28 * math.sin(t_sec * 6.0)
    a = int(255 * alpha_f * pulse)
    od = ImageDraw.Draw(canvas, "RGBA")
    x0, y0, x1, y1 = rect
    od.rounded_rectangle([x0 - 4, y0 - 4, x1 + 4, y1 + 4], radius=18, outline=(*color, int(a * 0.35)), width=8)
    od.rounded_rectangle([x0, y0, x1, y1], radius=15, outline=(*bright, a), width=3)
    if label:
        draw_pill(
            canvas,
            (x0 + x1) // 2,
            max(106, y0 - 46),
            label,
            F_BADGE,
            bg=(*color, int(238 * alpha_f)),
            fg=(255, 255, 255, int(255 * alpha_f)),
            pad_x=18,
            pad_y=7,
            centered=True,
        )


def paste_scaled_centered(
    canvas: Image.Image,
    img: Image.Image,
    cx: int,
    cy: int,
    scale: float = 1.0,
) -> tuple[int, int, int, int]:
    if abs(scale - 1.0) > 0.002:
        nw = max(2, int(round(img.width * scale)))
        nh = max(2, int(round(img.height * scale)))
        cur = img.resize((nw, nh), Image.Resampling.BILINEAR)
    else:
        cur = img
    x0 = cx - cur.width // 2
    y0 = cy - cur.height // 2
    blit(canvas, cur, x0, y0)
    return (x0, y0, x0 + cur.width, y0 + cur.height)


def build_bilibili_cover(
    studio: Image.Image,
    emblem: Image.Image,
    shot_ranch: Image.Image,
    shot_settle: Image.Image,
) -> None:
    """Render a bold, ultra-legible 1920x1080 Bilibili high-CTR cover showcasing BOTH Ranch Ledger & Desktop Assistant."""
    cover = studio.copy()

    # Dramatic warm terracotta + ranch-gold studio glow on right half
    glow = Image.new("RGBA", (W, H), (0, 0, 0, 0))
    gd = ImageDraw.Draw(glow)
    gd.ellipse([900, 100, 1980, 1060], fill=(217, 119, 87, 40))
    gd.ellipse([1040, 20, 1920, 620], fill=(229, 185, 92, 24))
    glow = glow.filter(ImageFilter.GaussianBlur(85))
    cover = Image.alpha_composite(cover, glow)

    # Right side layered floating real UI cards:
    # Back-top = Web Ranch Ledger (鸡/羊/牛 + Bitmask DP 最少转账), Front-bottom = Desktop Dual-Layer Settlement
    card_back = shot_ranch.resize(
        (900, int(round(900 * shot_ranch.height / shot_ranch.width))), Image.Resampling.LANCZOS
    )
    card_front = shot_settle.resize(
        (930, int(round(930 * shot_settle.height / shot_settle.width))), Image.Resampling.LANCZOS
    )

    cover.alpha_composite(card_back, (988, 44))
    cover.alpha_composite(card_front, (948, 392))

    # Left-side smooth scrim so bold typography pops even at tiny mobile thumbnail size
    scrim = Image.new("RGBA", (W, H), (0, 0, 0, 0))
    sd = ImageDraw.Draw(scrim)
    for x in range(0, 1060, 8):
        ratio = max(0.0, 1.0 - x / 1060.0)
        sd.rectangle([x, 0, x + 8, H], fill=(18, 18, 16, int(205 * (ratio ** 1.2))))
    cover = Image.alpha_composite(cover, scrim)

    lx = 82
    emb_sm = emblem.resize((58, 58), Image.Resampling.LANCZOS)
    cover.alpha_composite(emb_sm, (lx, 84))
    draw = ImageDraw.Draw(cover)
    draw.text((lx + 76, 94), "LOL 海克斯大乱斗 · 开源免费神器", font=load_font(28, True), fill=C_GOLD_BRIGHT)

    # Giant high-CTR 2-line headline
    f_big1 = load_font(112, True)
    f_big2 = load_font(116, True)
    draw.text((lx + 4, 186), "海克斯大乱斗", font=f_big1, fill=(0, 0, 0, 150))
    draw.text((lx, 182), "海克斯大乱斗", font=f_big1, fill=C_TEXT)

    draw.text((lx + 4, 324), "牧场账本神器", font=f_big2, fill=(0, 0, 0, 155))
    draw.text((lx, 320), "牧场账本神器", font=f_big2, fill=C_ACCENT)

    # Dual-tone accent bar (terracotta + gold)
    draw.rounded_rectangle([lx, 480, lx + 170, 490], radius=5, fill=C_ACCENT)
    draw.rounded_rectangle([lx + 182, 480, lx + 290, 490], radius=5, fill=C_GOLD)

    # Crisp value proposition line
    draw.text(
        (lx, 514),
        "自动抓伤害 · 鸡羊牛牧场 · 21111 算牛牛 · 最少转账",
        font=load_font(31, True),
        fill=C_TEXT_SEC,
    )

    # 3 bold high-contrast feature pills
    pill_y = 602
    pills = [
        ("三标签桌面助手 · 2+2+1 抽签 & >2/3 投票", (217, 119, 87, 56), C_ACCENT_BRIGHT, (217, 119, 87, 215)),
        ("鸡羊牛双显 · 把挂大比分 · Bitmask DP 转账", (229, 185, 92, 44), C_GOLD_BRIGHT, (229, 185, 92, 200)),
        ("7.8 MB 免安装 · WeGame 免管理员 · 开源免费", (91, 185, 140, 42), C_OK, (91, 185, 140, 195)),
    ]
    f_cpill = load_font(28, True)
    for label, bg, fg, bd in pills:
        draw_pill(cover, lx, pill_y, label, f_cpill, bg=bg, fg=(*fg, 255), border=bd, pad_x=26, pad_y=13)
        pill_y += 86

    # Clean footer URL strip (wide breathing room clear of front-bottom card)
    draw.text(
        (lx, 946),
        "hd.thewzy.com   ·   github.com/ekko030120/hex-aram-ledger",
        font=load_font(22, True),
        fill=(182, 178, 168, 255),
    )

    cover.convert("RGB").save(OUT_COVER, format="PNG", optimize=True)
    print(f"[OK] Saved Bilibili 1920x1080 cover -> {OUT_COVER}")


def main() -> None:
    timeline_path = AUDIO_DIR / "timeline.json"
    master_wav = AUDIO_DIR / "master_mix.wav"
    if not timeline_path.is_file() or not master_wav.is_file():
        raise FileNotFoundError("Run promo/generate_audio.py first!")

    tl = json.loads(timeline_path.read_text(encoding="utf-8"))
    total_sec = float(tl["total_sec"])
    scenes = tl["scenes"]
    total_frames = int(math.ceil(total_sec * FPS))

    print(f"[1/3] Preparing studio assets ({W}x{H} @ {FPS}fps, {total_frames} frames, {total_sec:.2f}s)...")
    studio = make_studio_base()
    emblem = Image.open(FAVICON_PATH).convert("RGBA")

    win_w = 1280
    win_match_dark, _ = make_framed_window(SHOTS_DIR / "01_match_dark_221.png", win_w)
    win_match_light, _ = make_framed_window(
        SHOTS_DIR / "05_match_light.png", win_w, border_rgba=(201, 100, 66, 155)
    )
    win_vote, _ = make_framed_window(SHOTS_DIR / "02_vote_drawer_dark.png", win_w)
    win_settle, _ = make_framed_window(SHOTS_DIR / "03_settlement_dark.png", win_w)
    win_lb, _ = make_framed_window(SHOTS_DIR / "04_leaderboard_dark.png", win_w)
    win_c10, _ = make_framed_window(SHOTS_DIR / "07_custom10_dark.png", win_w)
    win_manage, _ = make_framed_window(SHOTS_DIR / "08_manage_drawer.png", 1060)
    win_hud, _ = make_framed_window(SHOTS_DIR / "09_hud_overlay.png", 540, radius=18)

    # New Web Ranch Ledger 2x Retina framed windows (warm gold border)
    win_ranch, _ = make_framed_window(
        SHOTS_DIR / "11_web_ranch_settlement.png", win_w, border_rgba=(229, 185, 92, 165)
    )
    win_niuniu, _ = make_framed_window(
        SHOTS_DIR / "12_web_niuniu_dragon.png", win_w, border_rgba=(229, 185, 92, 165)
    )

    # Render 1920x1080 Bilibili Cover first
    build_bilibili_cover(studio, emblem, win_ranch, win_settle)

    rng = np.random.default_rng(777)
    particles = [
        (
            float(rng.uniform(40, W - 40)),
            float(rng.uniform(0, H)),
            float(rng.uniform(16, 48)),
            float(rng.uniform(2.0, 5.0)),
            int(rng.integers(0, 2)),
        )
        for _ in range(34)
    ]

    # Soft blurred preview background for Scene 0 Intro
    intro_ghost = win_ranch.resize(
        (1380, int(1380 * win_ranch.height / win_ranch.width)), Image.Resampling.LANCZOS
    )
    intro_ghost = intro_ghost.filter(ImageFilter.GaussianBlur(5))
    alpha_band = intro_ghost.getchannel("A").point(lambda v: int(v * 0.22))
    intro_ghost.putalpha(alpha_band)

    print(f"[2/3] Streaming {total_frames} frames directly into ffmpeg H.264/AAC encoder...", flush=True)
    studio_rgb = studio.convert("RGB")
    ff_log = PROMO_DIR / "ffmpeg_render.log"
    ff_cmd = [
        "ffmpeg",
        "-y",
        "-loglevel", "warning",
        "-f", "rawvideo",
        "-vcodec", "rawvideo",
        "-pix_fmt", "rgb24",
        "-s", f"{W}x{H}",
        "-r", str(FPS),
        "-i", "pipe:0",
        "-i", str(master_wav),
        "-c:v", "libx264",
        "-profile:v", "high",
        "-level", "4.1",
        "-preset", "fast",
        "-crf", "18",
        "-pix_fmt", "yuv420p",
        "-c:a", "aac",
        "-b:a", "192k",
        "-ar", "48000",
        "-movflags", "+faststart",
        "-shortest",
        str(OUT_MP4),
    ]
    ff_err_file = open(ff_log, "wb")
    ff = subprocess.Popen(ff_cmd, stdin=subprocess.PIPE, stdout=subprocess.DEVNULL, stderr=ff_err_file)
    assert ff.stdin is not None

    win_cy = 532

    try:
        for fi in range(total_frames):
            t = fi / FPS
            sc = scenes[-1]
            for cand in scenes:
                if cand["start"] <= t < cand["end"]:
                    sc = cand
                    break
            sid = sc["id"]
            st = max(0.0, t - sc["start"])
            sdur = max(0.1, sc["duration"])
            p = max(0.0, min(1.0, st / sdur))

            frame = studio_rgb.copy()
            draw_embers(frame, t, particles)

            # ---- SCENE RENDERERS ----
            if sid == "intro":
                gp = ease_out_cubic(min(1.0, p / 0.5))
                blit(frame, intro_ghost, (W - intro_ghost.width) // 2, 130 + int((1 - gp) * 40))

                ep = ease_out_cubic(min(1.0, p / 0.22))
                emb_sz = int(112 * (0.78 + 0.22 * ep))
                emb_im = emblem.resize((emb_sz, emb_sz), Image.Resampling.LANCZOS)
                blit(frame, emb_im, (W - emb_sz) // 2, 178 + int((1 - ep) * 28))

                draw_pill(
                    frame, W // 2, 318,
                    "LOL 海克斯大乱斗 · 开源一体化神器",
                    F_TAG,
                    bg=(229, 185, 92, int(44 * ep)),
                    fg=(243, 219, 166, int(255 * ep)),
                    border=(229, 185, 92, int(195 * ep)),
                    pad_x=26, pad_y=10, centered=True,
                )

                tp = ease_out_cubic(min(1.0, max(0.0, (p - 0.10) / 0.26)))
                draw = ImageDraw.Draw(frame, "RGBA")
                draw_centered_text(
                    draw, W // 2, 404 + int((1 - tp) * 30),
                    "海克斯大乱斗 · 牧场账本 & 桌面助手",
                    F_HUGE, (*C_TEXT, int(255 * tp)),
                )
                draw_centered_text(
                    draw, W // 2, 512 + int((1 - tp) * 20),
                    "桌面自动抓伤害 · 鸡羊牛牧场账本 · 21111 算牛牛 · 免费开源",
                    load_font(33, True), (*C_TEXT_SEC, int(255 * tp)),
                )

                line_w = int(360 * ease_out_cubic(min(1.0, max(0.0, (p - 0.22) / 0.24))))
                if line_w > 4:
                    draw.rounded_rectangle([W // 2 - line_w, 588, W // 2 + line_w, 594], radius=3, fill=C_ACCENT)

                tags = ["三标签桌面自动抓伤害", "鸡羊牛 · 把挂 · Bitmask DP", "5 位数算牛牛 · 21111 神龙炸弹"]
                tag_ws = []
                for lbl in tags:
                    bb = draw.textbbox((0, 0), lbl, font=F_TAG)
                    tag_ws.append((bb[2] - bb[0]) + 50)
                gap_t = 24
                tot_tw = sum(tag_ws) + gap_t * (len(tags) - 1)
                cur_x = (W - tot_tw) // 2
                for idx_t, (lbl, pw) in enumerate(zip(tags, tag_ws)):
                    tx = cur_x + pw // 2
                    cur_x += pw + gap_t
                    bp = ease_out_cubic(min(1.0, max(0.0, (p - (0.22 + idx_t * 0.08)) / 0.18)))
                    if bp > 0.02:
                        bd_col = (229, 185, 92, int(175 * bp)) if idx_t >= 1 else (217, 119, 87, int(175 * bp))
                        draw_pill(
                            frame, tx, 654 + int((1 - bp) * 24),
                            lbl, F_TAG,
                            bg=(46, 45, 42, int(238 * bp)),
                            fg=(246, 244, 238, int(255 * bp)),
                            border=bd_col,
                            pad_x=25, pad_y=13, centered=True,
                        )

            elif sid == "match":
                if p < 0.68:
                    draw_header_ribbon(frame, "01 / 对局", "极简三标签 · 大厅自动同步与 2+2+1 随机抽签", p)
                    ep = ease_out_cubic(min(1.0, p / 0.16))
                    y_slide = int((1 - ep) * 42)
                    sc_f = 0.96 + 0.04 * ep + 0.015 * p
                    box = paste_scaled_centered(frame, win_match_dark, W // 2, win_cy + y_slide, scale=sc_f)
                    if 0.22 < p < 0.64:
                        sa = min(1.0, (p - 0.22) / 0.08) * min(1.0, (0.64 - p) / 0.08)
                        wx0 = box[0] + int((box[2] - box[0]) * 0.642)
                        wx1 = box[0] + int((box[2] - box[0]) * 0.942)
                        wy0 = box[1] + int((box[3] - box[1]) * 0.258)
                        wy1 = box[1] + int((box[3] - box[1]) * 0.555)
                        draw_spotlight_box(frame, (wx0, wy0, wx1, wy1), t, sa, "")
                        draw_pill(
                            frame,
                            (wx0 + wx1) // 2,
                            wy1 + 16,
                            "C 组 ×2 单人双倍 · 专属高亮",
                            F_BADGE,
                            bg=(217, 119, 87, int(238 * sa)),
                            fg=(255, 255, 255, int(255 * sa)),
                            pad_x=18, pad_y=7, centered=True,
                        )
                else:
                    tp = ease_in_out_cubic((p - 0.68) / 0.14)
                    draw_header_ribbon(frame, "01 / 扩展", "十人自定义 · 5v5 蓝红阵营自动分组", min(1.0, tp * 0.8 + 0.2))
                    off = int(tp * 220)
                    if tp < 0.98:
                        old_im = win_match_dark.copy()
                        old_im.putalpha(old_im.getchannel("A").point(lambda v: int(v * (1.0 - tp))))
                        paste_scaled_centered(frame, old_im, W // 2 - off, win_cy, scale=1.0)
                    new_im = win_c10.copy()
                    if tp < 0.98:
                        new_im.putalpha(new_im.getchannel("A").point(lambda v: int(v * tp)))
                    paste_scaled_centered(frame, new_im, W // 2 + int((1 - tp) * 180), win_cy, scale=1.0)

            elif sid == "theme":
                draw_header_ribbon(frame, "02 / 颜值", "暖炭灰暗色 / 暖羊皮纸浅色 · 三级客户端原画背景", p)
                wipe = ease_in_out_cubic(max(0.0, min(1.0, (p - 0.16) / 0.52)))
                wx = (W - win_match_dark.width) // 2
                wy = win_cy - win_match_dark.height // 2
                split_x = int(win_match_dark.width * wipe)

                comp = win_match_dark.copy()
                if split_x > 0:
                    light_crop = win_match_light.crop((0, 0, split_x, win_match_light.height))
                    comp.paste(light_crop, (0, 0))
                blit(frame, comp, wx, wy)

                if 0.01 < wipe < 0.99:
                    bx = wx + split_x
                    beam = Image.new("RGBA", (60, win_match_dark.height), (0, 0, 0, 0))
                    bd = ImageDraw.Draw(beam)
                    bd.rectangle([20, 38, 40, win_match_dark.height - 38], fill=(217, 119, 87, 140))
                    beam = beam.filter(ImageFilter.GaussianBlur(10))
                    blit(frame, beam, bx - 30, wy)
                    ImageDraw.Draw(frame, "RGBA").line(
                        [(bx, wy + 44), (bx, wy + win_match_dark.height - 44)],
                        fill=(255, 232, 214, 255),
                        width=3,
                    )
                    draw_pill(
                        frame, bx, wy + win_match_dark.height - 94,
                        "暖羊皮纸浅色 · 暖炭灰暗色",
                        F_BADGE,
                        bg=(217, 119, 87, 235),
                        fg=(255, 255, 255, 255),
                        pad_x=18, pad_y=7, centered=True,
                    )

            elif sid == "vote":
                draw_header_ribbon(frame, "03 / 投票", "非阻塞底部抽屉 · 严格 >2/3 系数投票", p)
                ep = ease_out_cubic(min(1.0, p / 0.18))
                sc_f = 0.97 + 0.04 * ep + 0.025 * p
                box = paste_scaled_centered(frame, win_vote, W // 2, win_cy - int(p * 18) + int((1 - ep) * 28), scale=sc_f)

                if p > 0.22:
                    sa = min(1.0, (p - 0.22) / 0.12)
                    wx0 = box[0] + int((box[2] - box[0]) * 0.045)
                    wx1 = box[0] + int((box[2] - box[0]) * 0.955)
                    wy0 = box[1] + int((box[3] - box[1]) * 0.72)
                    wy1 = box[1] + int((box[3] - box[1]) * 0.96)
                    draw_spotlight_box(
                        frame,
                        (wx0, wy0, wx1, wy1),
                        t, sa,
                        "1.00× ~ 5.00× 精确计分 · 房主自动赞成 · 当事非房主回避 · 提前自动否决",
                    )

            elif sid == "settle":
                draw_header_ribbon(frame, "04 / 结算", "赛后瞬间自动抓伤害 · 同刻度双层伤害占比条", p)
                ep = ease_out_cubic(min(1.0, p / 0.16))
                sc_f = 0.96 + 0.045 * ep + 0.02 * p
                box = paste_scaled_centered(frame, win_settle, W // 2, win_cy + int((1 - ep) * 32), scale=sc_f)

                if 0.18 < p < 0.56:
                    sa = min(1.0, (p - 0.18) / 0.09) * min(1.0, (0.56 - p) / 0.09)
                    wx0 = box[0] + int((box[2] - box[0]) * 0.055)
                    wx1 = box[0] + int((box[2] - box[0]) * 0.945)
                    wy0 = box[1] + int((box[3] - box[1]) * 0.198)
                    wy1 = box[1] + int((box[3] - box[1]) * 0.331)
                    draw_spotlight_box(frame, (wx0, wy0, wx1, wy1), t, sa, "")
                    draw_pill(
                        frame,
                        box[0] + int((box[2] - box[0]) * 0.65),
                        (wy0 + wy1) // 2 - 19,
                        "Hero 胜者横幅 · 最终计分一目了然",
                        F_BADGE,
                        bg=(217, 119, 87, int(238 * sa)),
                        fg=(255, 255, 255, int(255 * sa)),
                        pad_x=18, pad_y=7, centered=True,
                    )
                elif p >= 0.56:
                    sa = min(1.0, (p - 0.56) / 0.10)
                    wx0 = box[0] + int((box[2] - box[0]) * 0.055)
                    wx1 = box[0] + int((box[2] - box[0]) * 0.945)
                    wy0 = box[1] + int((box[3] - box[1]) * 0.365)
                    wy1 = box[1] + int((box[3] - box[1]) * 0.548)
                    draw_spotlight_box(frame, (wx0, wy0, wx1, wy1), t, sa, "")
                    draw_pill(
                        frame,
                        box[0] + int((box[2] - box[0]) * 0.67),
                        wy1 - 52,
                        "同刻度双层对比：原始 27.4% → 单人双倍反超 41.4%",
                        F_BADGE,
                        bg=(217, 119, 87, int(238 * sa)),
                        fg=(255, 255, 255, int(255 * sa)),
                        pad_x=18, pad_y=7, centered=True,
                    )

            elif sid == "leaderboard":
                draw_header_ribbon(frame, "05 / 总榜", "今晚有效局数 · 胜场领跑 · 单局最高自动汇总", p)
                ep = ease_out_cubic(min(1.0, p / 0.16))
                sc_f = 0.97 + 0.03 * ep + 0.02 * p
                box = paste_scaled_centered(frame, win_lb, W // 2, win_cy + int((1 - ep) * 28), scale=sc_f)

                if p > 0.24:
                    sa = min(1.0, (p - 0.24) / 0.10)
                    wx0 = box[0] + int((box[2] - box[0]) * 0.055)
                    wx1 = box[0] + int((box[2] - box[0]) * 0.945)
                    wy0 = box[1] + int((box[3] - box[1]) * 0.200)
                    wy1 = box[1] + int((box[3] - box[1]) * 0.340)
                    draw_spotlight_box(frame, (wx0, wy0, wx1, wy1), t, sa, "")
                    draw_pill(
                        frame, W // 2, wy1 + 26,
                        "重开局自动剔除 · 一键复制今晚总榜发群复盘",
                        F_BADGE,
                        bg=(217, 119, 87, int(235 * sa)),
                        fg=(255, 255, 255, int(255 * sa)),
                        pad_x=20, pad_y=6, centered=True,
                    )

            elif sid == "ranch":
                draw_header_ribbon(
                    frame, "06 / 牧场账本",
                    "鸡 / 羊 / 牛 / 馒头双显 · 跨局把挂 · Bitmask DP 全局最少转账",
                    p, accent=C_GOLD, accent_bright=C_GOLD_BRIGHT,
                )
                ep = ease_out_cubic(min(1.0, p / 0.15))
                sc_f = 0.965 + 0.035 * ep + 0.015 * p
                box = paste_scaled_centered(frame, win_ranch, W // 2, win_cy + int((1 - ep) * 30), scale=sc_f)

                bw = box[2] - box[0]
                bh = box[3] - box[1]
                if 0.14 < p < 0.52:
                    sa = min(1.0, (p - 0.14) / 0.08) * min(1.0, (0.52 - p) / 0.08)
                    wx0 = box[0] + int(bw * 0.248)
                    wx1 = box[0] + int(bw * 0.752)
                    wy0 = box[1] + int(bh * 0.168)
                    wy1 = box[1] + int(bh * 0.438)
                    draw_spotlight_box(frame, (wx0, wy0, wx1, wy1), t, sa, "", color=C_GOLD, bright=C_GOLD_BRIGHT)
                    # Place floating badge cleanly in the empty dark band to the right of sub-tabs (zero overlap!)
                    draw_pill(
                        frame, box[0] + int(bw * 0.565), box[1] + int(bh * 0.124),
                        "Bitmask DP 最少 5 笔 · 鸡/羊/牛双显 · 100% 零和",
                        F_SMALL,
                        bg=(184, 134, 42, int(244 * sa)),
                        fg=(255, 252, 240, int(255 * sa)),
                        pad_x=16, pad_y=6, centered=True,
                    )
                elif p >= 0.52:
                    sa = min(1.0, (p - 0.52) / 0.09)
                    wx0 = box[0] + int(bw * 0.248)
                    wx1 = box[0] + int(bw * 0.752)
                    wy0 = box[1] + int(bh * 0.442)
                    wy1 = box[1] + int(bh * 0.836)
                    draw_spotlight_box(frame, (wx0, wy0, wx1, wy1), t, sa, "", color=C_GOLD, bright=C_GOLD_BRIGHT)
                    # Place badge cleanly in the wide empty middle of the 把挂大比分 card (zero text behind!)
                    draw_pill(
                        frame, box[0] + int(bw * 0.545), box[1] + int(bh * 0.772),
                        "全员盈亏排行 · 中途下桌结清 · 跨局把挂大比分",
                        F_SMALL,
                        bg=(184, 134, 42, int(244 * sa)),
                        fg=(255, 252, 240, int(255 * sa)),
                        pad_x=16, pad_y=6, centered=True,
                    )

            elif sid == "niuniu":
                draw_header_ribbon(
                    frame, "07 / 伤害算牛牛",
                    "5 位数伤害算牛牛 · C(n,5) 最优枚举 · 21111 神龙炸弹",
                    p, accent=C_GOLD, accent_bright=C_GOLD_BRIGHT,
                )
                ep = ease_out_cubic(min(1.0, p / 0.15))
                sc_f = 0.965 + 0.035 * ep + 0.015 * p
                box = paste_scaled_centered(frame, win_niuniu, W // 2, win_cy + int((1 - ep) * 28), scale=sc_f)

                bw = box[2] - box[0]
                bh = box[3] - box[1]
                if 0.14 < p < 0.58:
                    sa = min(1.0, (p - 0.14) / 0.08) * min(1.0, (0.58 - p) / 0.08)
                    wx0 = box[0] + int(bw * 0.256)
                    wx1 = box[0] + int(bw * 0.744)
                    wy0 = box[1] + int(bh * 0.258)
                    wy1 = box[1] + int(bh * 0.412)
                    draw_spotlight_box(frame, (wx0, wy0, wx1, wy1), t, sa, "", color=C_GOLD, bright=C_GOLD_BRIGHT)
                    # Place badge cleanly in the pure empty band to the right of sub-tabs (zero overlap!)
                    draw_pill(
                        frame, box[0] + int(bw * 0.575), box[1] + int(bh * 0.124),
                        "21111 秒认神龙炸弹 (15×) · 6/7 位枚举最优 5 位",
                        F_SMALL,
                        bg=(184, 134, 42, int(244 * sa)),
                        fg=(255, 252, 240, int(255 * sa)),
                        pad_x=16, pad_y=6, centered=True,
                    )
                elif p >= 0.58:
                    sa = min(1.0, (p - 0.58) / 0.09)
                    wx0 = box[0] + int(bw * 0.246)
                    wx1 = box[0] + int(bw * 0.754)
                    wy0 = box[1] + int(bh * 0.582)
                    wy1 = box[1] + int(bh * 0.838)
                    draw_spotlight_box(frame, (wx0, wy0, wx1, wy1), t, sa, "", color=C_OK, bright=(134, 224, 180))
                    # Place badge cleanly inside the empty lower half of the right card (zero overlap, directly inside spotlight!)
                    draw_pill(
                        frame, box[0] + int(bw * 0.625), box[1] + int(bh * 0.760),
                        "尾数炸金花 + 零和拼手气拆包",
                        F_SMALL,
                        bg=(42, 138, 96, int(244 * sa)),
                        fg=(255, 255, 255, int(255 * sa)),
                        pad_x=16, pad_y=7, centered=True,
                    )

            elif sid == "extras":
                draw_header_ribbon(frame, "08 / 进阶", "置顶 HUD · 三禁海克斯 · WeGame 免管理员直连", p)
                ep = ease_out_cubic(min(1.0, p / 0.16))
                paste_scaled_centered(frame, win_manage, W // 2 - 300, win_cy + int((1 - ep) * 26), scale=0.96)

                hp = ease_out_cubic(min(1.0, max(0.0, (p - 0.14) / 0.20)))
                bob = int(math.sin(t * 2.6) * 7)
                hud_cx = W - 335 + int((1 - hp) * 140)
                hud_cy = 435 + bob
                paste_scaled_centered(frame, win_hud, hud_cx, hud_cy, scale=1.0)
                draw_pill(
                    frame, hud_cx, hud_cy - 196,
                    "Win32 游戏内置顶悬浮窗 (HUD)",
                    F_BADGE,
                    bg=(217, 119, 87, int(235 * hp)),
                    fg=(255, 255, 255, int(255 * hp)),
                    pad_x=20, pad_y=8, centered=True,
                )

                chips = [
                    "三禁海克斯自动检出 (1025/1310/2032)",
                    "WeGame 免管理员抓伤害 · 一键 UAC 兜底",
                    "公网多桌扫码同步 (https://hd.thewzy.com)",
                ]
                cy_c = 635
                for idx_c, txt_c in enumerate(chips):
                    cp = ease_out_cubic(min(1.0, max(0.0, (p - (0.24 + idx_c * 0.10)) / 0.18)))
                    if cp > 0.02:
                        draw_pill(
                            frame, hud_cx, cy_c + int((1 - cp) * 18),
                            txt_c, F_SMALL,
                            bg=(38, 38, 36, int(238 * cp)),
                            fg=(244, 242, 236, int(255 * cp)),
                            border=(91, 185, 140, int(175 * cp)),
                            pad_x=20, pad_y=10, centered=True,
                        )
                    cy_c += 58

            elif sid == "outro":
                ep = ease_out_cubic(min(1.0, p / 0.18))
                emb_big = emblem.resize((104, 104), Image.Resampling.LANCZOS)
                blit(frame, emb_big, (W - 104) // 2, 72 + int((1 - ep) * 24))

                draw = ImageDraw.Draw(frame, "RGBA")
                draw_centered_text(
                    draw, W // 2, 198 + int((1 - ep) * 18),
                    "海克斯大乱斗 · 牧场账本 & 桌面助手",
                    F_HERO, (*C_TEXT, int(255 * ep)),
                )
                draw_centered_text(
                    draw, W // 2, 272 + int((1 - ep) * 14),
                    "桌面自动抓伤害 · 鸡羊牛牧场 · 21111 算牛牛 · Bitmask DP 最少转账",
                    load_font(28, True), (*C_TEXT_SEC, int(255 * ep)),
                )

                cards = [
                    ("7.8 MB", "单文件免安装 · 双击即用"),
                    ("严格只读", "WeGame 免管理员 · 零修改"),
                    ("MIT 开源", "官网直连 + 双加速镜像"),
                ]
                card_w, card_h, gap = 390, 140, 34
                start_x = (W - (card_w * 3 + gap * 2)) // 2
                for ci, (big_v, desc_v) in enumerate(cards):
                    cp = ease_out_cubic(min(1.0, max(0.0, (p - (0.12 + ci * 0.08)) / 0.16)))
                    if cp > 0.02:
                        cx0 = start_x + ci * (card_w + gap)
                        cy0 = 338 + int((1 - cp) * 22)
                        ov = Image.new("RGBA", (card_w + 4, card_h + 4), (0, 0, 0, 0))
                        od = ImageDraw.Draw(ov)
                        od.rounded_rectangle(
                            [1, 1, card_w + 1, card_h + 1],
                            radius=20,
                            fill=(44, 43, 40, int(235 * cp)),
                            outline=(217, 119, 87, int(155 * cp)),
                            width=2,
                        )
                        draw_centered_text(od, card_w // 2, 22, big_v, F_KPI, (*C_ACCENT_BRIGHT, int(255 * cp)))
                        draw_centered_text(od, card_w // 2, 88, desc_v, F_BADGE, (*C_TEXT_SEC, int(255 * cp)))
                        blit(frame, ov, cx0, cy0)

                up = ease_out_cubic(min(1.0, max(0.0, (p - 0.30) / 0.18)))
                if up > 0.02:
                    draw_pill(
                        frame, W // 2, 520 + int((1 - up) * 16),
                        "在线牧场账本 & 官网高速直连：https://hd.thewzy.com",
                        F_URL,
                        bg=(36, 36, 34, int(242 * up)),
                        fg=(246, 244, 238, int(255 * up)),
                        border=(91, 185, 140, int(190 * up)),
                        pad_x=32, pad_y=12, centered=True,
                    )
                    draw_pill(
                        frame, W // 2, 594 + int((1 - up) * 16),
                        "GitHub 开源：github.com/ekko030120/hex-aram-ledger  (支持 ghfast.top / gh-proxy.com 双镜像)",
                        F_URL,
                        bg=(36, 36, 34, int(242 * up)),
                        fg=(243, 219, 166, int(255 * up)),
                        border=(229, 185, 92, int(180 * up)),
                        pad_x=30, pad_y=12, centered=True,
                    )
                    draw_pill(
                        frame, W // 2, 672 + int((1 - up) * 16),
                        "点赞 · 投币 · 收藏   支持免费开源开黑神器！",
                        load_font(30, True),
                        bg=(217, 119, 87, int(244 * up)),
                        fg=(255, 255, 255, int(255 * up)),
                        pad_x=42, pad_y=15, centered=True,
                    )

            # ---- SYNCED SUBTITLE PILL ----
            sub_alpha = 0.0
            if sc["vo_start"] - 0.05 <= t <= sc["vo_end"] + 0.20:
                fi_a = min(1.0, max(0.0, (t - (sc["vo_start"] - 0.05)) / 0.16))
                fo_a = min(1.0, max(0.0, ((sc["vo_end"] + 0.20) - t) / 0.18))
                sub_alpha = min(fi_a, fo_a)
            draw_subtitle(frame, sc["subtitle"], sub_alpha)

            if t < 0.35:
                fade = ease_out_cubic(t / 0.35)
                arr = np.asarray(frame, dtype=np.float32) * fade
                raw_bytes = arr.astype(np.uint8).tobytes()
            elif total_sec - t < 0.55:
                fade = ease_out_cubic(max(0.0, (total_sec - t) / 0.55))
                arr = np.asarray(frame, dtype=np.float32) * fade
                raw_bytes = arr.astype(np.uint8).tobytes()
            else:
                raw_bytes = frame.tobytes()

            ff.stdin.write(raw_bytes)
            if fi % 240 == 0 or fi == total_frames - 1:
                print(f"      Rendered frame {fi + 1}/{total_frames} ({(fi + 1) * 100 // total_frames}%)", flush=True)

        ff.stdin.close()
        rc = ff.wait()
        ff_err_file.close()
        if rc != 0:
            err_txt = ff_log.read_text(encoding="utf-8", errors="replace")
            raise RuntimeError(f"ffmpeg failed (exit {rc}): {err_txt[-1000:]}")
    finally:
        if not ff_err_file.closed:
            ff_err_file.close()
        if ff.poll() is None:
            ff.kill()

    size_mb = OUT_MP4.stat().st_size / (1024 * 1024)
    print(f"[3/3] [OK] Rendered {OUT_MP4} ({size_mb:.2f} MB, 1920x1080 H.264/AAC)", flush=True)


if __name__ == "__main__":
    main()

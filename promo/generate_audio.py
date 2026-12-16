#!/usr/bin/env python3
"""
Generate synced neural Chinese voiceover (edge-tts zh-CN-YunxiNeural),
copyright-free 124 BPM warm synth-chill BGM + scene SFX (numpy/scipy),
sidechain-ducked mix normalized to -16 LUFS, plus timeline.json & .srt subtitles.
"""

from __future__ import annotations

import asyncio
import json
import math
import subprocess
from pathlib import Path

import edge_tts
import numpy as np
from scipy.io import wavfile
from scipy.signal import butter, filtfilt

PROMO_DIR = Path(__file__).resolve().parent
AUDIO_DIR = PROMO_DIR / "audio"
VOICE = "zh-CN-YunxiNeural"
RATE = "+22%"
SR = 48000

SCENES = [
    {
        "id": "intro",
        "lead_in": 0.16,
        "tail_pad": 0.18,
        "text": "海克斯大乱斗开黑，还在手算鸡羊牛、手搓伤害凑十吗？",
        "subtitle": "海克斯大乱斗开黑，还在手算鸡羊牛、手搓伤害凑十吗？",
        "sfx": "drop",
    },
    {
        "id": "match",
        "lead_in": 0.12,
        "tail_pad": 0.18,
        "text": "极简三标签桌面助手，大厅自动同步，二加二加一单人双倍、个人赛、十人自定义一键抽签！",
        "subtitle": "Windows 极简三标签 · 大厅自动同步，2+2+1 单人双倍 / 个人赛 / 十人自定义",
        "sfx": "whoosh",
    },
    {
        "id": "theme",
        "lead_in": 0.12,
        "tail_pad": 0.18,
        "text": "暖炭灰暗色与羊皮纸浅色一键切换，还能同步客户端原画做背景。",
        "subtitle": "暖炭灰暗色 / 暖羊皮纸浅色一键切换 · 三档客户端原画背景",
        "sfx": "shimmer",
    },
    {
        "id": "vote",
        "lead_in": 0.12,
        "tail_pad": 0.18,
        "text": "无遮挡底部抽屉系数投票，严格超三分之二生效，当事非房主自动回避！",
        "subtitle": "非阻塞底部抽屉系数投票 · 严格 >2/3 通过，当事非房主自动回避",
        "sfx": "chime",
    },
    {
        "id": "settle",
        "lead_in": 0.12,
        "tail_pad": 0.22,
        "text": "赛后秒抓精准伤害，同刻度双层横条对比原始与最终计分，单人双倍反超一目了然！",
        "subtitle": "赛后自动抓伤害 · 同刻度双层占比条 · 自动识别 3 分钟重开作废",
        "sfx": "impact",
    },
    {
        "id": "leaderboard",
        "lead_in": 0.12,
        "tail_pad": 0.18,
        "text": "今晚有效局数、胜场与单局最高自动汇总总榜，一键复制战报发群。",
        "subtitle": "今晚有效局数 · 胜场领跑 · 单局最高自动汇总，一键复制战报",
        "sfx": "chime",
    },
    {
        "id": "ranch",
        "lead_in": 0.12,
        "tail_pad": 0.22,
        "text": "联动在线牧场算分：鸡羊牛馒头双显、跨局把挂大比分、中途下桌清分，局末动态规划算出最少步数清分！",
        "subtitle": "海克斯牧场算分 · 鸡/羊/牛/馒头双显 · 跨局把挂 · Bitmask DP 全局最少步数清分",
        "sfx": "impact",
    },
    {
        "id": "niuniu",
        "lead_in": 0.12,
        "tail_pad": 0.20,
        "text": "五位数伤害凑十自动枚举最优五位，二一一一一秒认五小四同满贯，还带末三位比拼！",
        "subtitle": "5 位数伤害凑十 · C(n,5) 最优枚举 · 21111 五小四同 (15×) · 末三位比拼",
        "sfx": "shimmer",
    },
    {
        "id": "extras",
        "lead_in": 0.12,
        "tail_pad": 0.18,
        "text": "管理抽屉收纳置顶悬浮窗、三禁海克斯检出、WeGame 免管理员抓伤害与公网多桌扫码联机。",
        "subtitle": "原生置顶 HUD · 三禁海克斯检出 · WeGame 免管理员自动抓伤害 · 扫码联机",
        "sfx": "whoosh",
    },
    {
        "id": "outro",
        "lead_in": 0.12,
        "tail_pad": 0.72,
        "text": "七点八兆免安装，本地只读接口，开源免费！官网直连与双镜像见简介置顶，记得三连支持！",
        "subtitle": "7.8 MB 单文件免安装 · 本地只读接口 · 开源免费，直连与双镜像见简介置顶",
        "sfx": "resolve",
    },
]


async def synth_voice_clips() -> None:
    AUDIO_DIR.mkdir(parents=True, exist_ok=True)
    for idx, sc in enumerate(SCENES):
        mp3_path = AUDIO_DIR / f"vo_{idx:02d}_{sc['id']}.mp3"
        wav_path = AUDIO_DIR / f"vo_{idx:02d}_{sc['id']}.wav"
        comm = edge_tts.Communicate(sc["text"], VOICE, rate=RATE)
        await comm.save(str(mp3_path))
        subprocess.run(
            [
                "ffmpeg",
                "-y",
                "-i",
                str(mp3_path),
                "-ar",
                str(SR),
                "-ac",
                "1",
                "-c:a",
                "pcm_s16le",
                str(wav_path),
            ],
            check=True,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )


def read_mono_float(wav_path: Path) -> np.ndarray:
    sr, data = wavfile.read(str(wav_path))
    assert sr == SR, f"expected {SR}Hz got {sr}"
    if data.ndim > 1:
        data = data.mean(axis=1)
    sig = data.astype(np.float32) / 32768.0
    # Trim baked-in edge-tts leading (~180ms) and trailing (~800ms) dead silence for crisp pacing
    nz = np.where(np.abs(sig) > 0.012)[0]
    if len(nz) > 0:
        lead = int(0.035 * SR)
        tail = int(0.065 * SR)
        i0 = max(0, int(nz[0]) - lead)
        i1 = min(len(sig), int(nz[-1]) + tail)
        sig = sig[i0:i1].copy()
        fade = min(int(0.015 * SR), len(sig) // 4)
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
    """Synthesize a crisp, uplifting, copyright-free 124 BPM warm-electronic stereo groove."""
    n = int(math.ceil(total_sec * SR))
    t = np.arange(n, dtype=np.float32) / SR
    bpm = 124.0
    beat_sec = 60.0 / bpm
    bar_sec = beat_sec * 4.0

    # Warm uplifting progression in A minor / F major7 / C major7 / G6 (frequencies in Hz)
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
        pump = 0.55 + 0.45 * np.minimum(1.0, beat_phase / 0.35)

        pad_l = np.zeros_like(lt)
        pad_r = np.zeros_like(lt)
        for k, freq in enumerate(chords[ci]):
            detune = 1.0 + (0.0025 if k % 2 == 0 else -0.0025)
            pad_l += np.sin(2 * np.pi * freq * lt) * 0.16 + np.sin(2 * np.pi * freq * 2.0 * lt) * 0.03
            pad_r += np.sin(2 * np.pi * freq * detune * lt + 0.3) * 0.16 + np.sin(2 * np.pi * freq * 2.0 * lt) * 0.03

        bf = bass_roots[ci]
        bass = (np.sin(2 * np.pi * bf * lt) * 0.24 + np.sin(2 * np.pi * bf * 2.0 * lt) * 0.07) * pump * env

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
            sig = (np.sin(2 * np.pi * af * st) + 0.30 * np.sin(2 * np.pi * af * 2.0 * st)) * pluck_env * 0.085
            pan = 0.35 if step % 2 == 0 else 0.65
            left[s0:s1] += sig * (1.0 - pan)
            right[s0:s1] += sig * pan

    rng = np.random.default_rng(2026)
    num_beats = int(math.ceil(total_sec / beat_sec))
    for b in range(num_beats):
        b0 = int(b * beat_sec * SR)
        if b % 2 == 0:
            k_len = min(n - b0, int(0.16 * SR))
            if k_len > 0:
                kt = np.arange(k_len, dtype=np.float32) / SR
                freq_sweep = 48.0 + 95.0 * np.exp(-kt * 32.0)
                phase = 2.0 * np.pi * np.cumsum(freq_sweep) / SR
                kick = np.sin(phase) * np.exp(-kt * 16.0) * 0.26
                left[b0 : b0 + k_len] += kick
                right[b0 : b0 + k_len] += kick

        if b % 2 == 1:
            sn_len = min(n - b0, int(0.11 * SR))
            if sn_len > 0:
                st = np.arange(sn_len, dtype=np.float32) / SR
                noise = rng.standard_normal(sn_len).astype(np.float32)
                snare = (noise * 0.7 + np.sin(2 * np.pi * 195.0 * st) * 0.3) * np.exp(-st * 28.0) * 0.11
                left[b0 : b0 + sn_len] += snare
                right[b0 : b0 + sn_len] += snare

        h0 = int((b + 0.5) * beat_sec * SR)
        h_len = min(n - h0, int(0.045 * SR))
        if h_len > 0 and h0 < n:
            ht = np.arange(h_len, dtype=np.float32) / SR
            hh = rng.standard_normal(h_len).astype(np.float32) * np.exp(-ht * 65.0) * 0.045
            left[h0 : h0 + h_len] += hh * 0.85
            right[h0 : h0 + h_len] += hh * 1.15

    left = lowpass(left, 6800.0, order=2)
    right = lowpass(right, 6800.0, order=2)

    fade_in = np.minimum(1.0, t / 0.6)
    fade_out = np.minimum(1.0, np.maximum(0.0, (total_sec - t) / 1.5))
    env_master = fade_in * fade_out
    stereo = np.stack([left * env_master, right * env_master], axis=1)
    peak = float(np.max(np.abs(stereo))) + 1e-6
    return (stereo / peak) * 0.65


def add_sfx(mix: np.ndarray, start_sec: float, kind: str) -> None:
    """Inject crisp synthesized UI transition SFX into the stereo mix."""
    n = mix.shape[0]
    i0 = max(0, int(start_sec * SR))
    rng = np.random.default_rng(abs(hash((kind, int(start_sec * 100)))) % (2**31))

    if kind == "drop":
        dur = 0.55
        ln = min(n - i0, int(dur * SR))
        if ln <= 0:
            return
        t = np.arange(ln, dtype=np.float32) / SR
        f = 135.0 * np.exp(-t * 4.5) + 46.0
        sig = np.sin(2 * np.pi * np.cumsum(f) / SR) * np.exp(-t * 4.2) * 0.24
        chime = np.sin(2 * np.pi * 659.25 * t) * np.exp(-t * 8.0) * 0.09
        mix[i0 : i0 + ln, 0] += sig + chime
        mix[i0 : i0 + ln, 1] += sig + chime

    elif kind == "whoosh":
        dur = 0.34
        ln = min(n - i0, int(dur * SR))
        if ln <= 0:
            return
        t = np.arange(ln, dtype=np.float32) / SR
        noise = lowpass(rng.standard_normal(ln).astype(np.float32), 1800.0, order=2)
        env = np.sin(np.pi * t / dur) ** 1.6
        sig = noise * env * 0.14
        mix[i0 : i0 + ln, 0] += sig * 0.85
        mix[i0 : i0 + ln, 1] += sig * 1.15

    elif kind == "shimmer":
        dur = 0.55
        ln = min(n - i0, int(dur * SR))
        if ln <= 0:
            return
        t = np.arange(ln, dtype=np.float32) / SR
        env = np.exp(-t * 5.2) * np.minimum(1.0, t / 0.02)
        sig_l = (np.sin(2 * np.pi * 880.0 * t) + 0.6 * np.sin(2 * np.pi * 1318.5 * t)) * env * 0.075
        sig_r = (np.sin(2 * np.pi * 1046.5 * t) + 0.6 * np.sin(2 * np.pi * 1568.0 * t)) * env * 0.075
        mix[i0 : i0 + ln, 0] += sig_l
        mix[i0 : i0 + ln, 1] += sig_r

    elif kind == "chime":
        dur = 0.42
        ln = min(n - i0, int(dur * SR))
        if ln <= 0:
            return
        t = np.arange(ln, dtype=np.float32) / SR
        env = np.exp(-t * 8.5) * np.minimum(1.0, t / 0.008)
        sig = (np.sin(2 * np.pi * 783.99 * t) + 0.5 * np.sin(2 * np.pi * 1174.66 * t)) * env * 0.095
        mix[i0 : i0 + ln, 0] += sig
        mix[i0 : i0 + ln, 1] += sig

    elif kind == "impact":
        dur = 0.65
        ln = min(n - i0, int(dur * SR))
        if ln <= 0:
            return
        t = np.arange(ln, dtype=np.float32) / SR
        boom = np.sin(2 * np.pi * (95.0 * np.exp(-t * 8.0) + 48.0) * t) * np.exp(-t * 5.0) * 0.22
        chord = (
            np.sin(2 * np.pi * 523.25 * t)
            + np.sin(2 * np.pi * 659.25 * t)
            + np.sin(2 * np.pi * 783.99 * t)
        ) * np.exp(-t * 4.5) * 0.055
        mix[i0 : i0 + ln, 0] += boom + chord
        mix[i0 : i0 + ln, 1] += boom + chord

    elif kind == "resolve":
        dur = 1.1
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
    print("[1/3] Synthesizing Chinese neural voiceover (zh-CN-YunxiNeural)...")
    asyncio.run(synth_voice_clips())

    timeline = []
    cursor = 0.0
    clips: list[tuple[float, np.ndarray]] = []

    for idx, sc in enumerate(SCENES):
        wav_path = AUDIO_DIR / f"vo_{idx:02d}_{sc['id']}.wav"
        vo = read_mono_float(wav_path)
        vo_dur = len(vo) / SR

        start = cursor
        vo_start = start + sc["lead_in"]
        vo_end = vo_start + vo_dur
        end = vo_end + sc["tail_pad"]

        timeline.append(
            {
                "index": idx,
                "id": sc["id"],
                "start": round(start, 3),
                "vo_start": round(vo_start, 3),
                "vo_end": round(vo_end, 3),
                "end": round(end, 3),
                "duration": round(end - start, 3),
                "text": sc["text"],
                "subtitle": sc["subtitle"],
                "sfx": sc["sfx"],
            }
        )
        clips.append((vo_start, vo))
        cursor = end

    total_sec = round(cursor, 3)
    print(f"[2/3] Mixing {len(SCENES)} voice tracks + 124 BPM synth BGM + SFX ({total_sec:.2f}s)...")

    bgm = synth_bgm(total_sec)
    n = bgm.shape[0]
    voice_track = np.zeros(n, dtype=np.float32)

    for vo_start, vo in clips:
        i0 = int(vo_start * SR)
        i1 = min(n, i0 + len(vo))
        voice_track[i0:i1] += vo[: i1 - i0]

    vo_activity = (np.abs(voice_track) > 0.015).astype(np.float32)
    win = int(0.28 * SR)
    kernel = np.ones(win, dtype=np.float32) / win
    smooth_act = np.convolve(vo_activity, kernel, mode="same")
    duck = np.clip(1.0 - smooth_act * 1.8, 0.20, 1.0).astype(np.float32)

    mix = np.zeros((n, 2), dtype=np.float32)
    mix[:, 0] = bgm[:, 0] * duck * 0.30 + voice_track * 0.92
    mix[:, 1] = bgm[:, 1] * duck * 0.30 + voice_track * 0.92

    for item in timeline:
        add_sfx(mix, item["start"] + 0.04, item["sfx"])

    mix = np.tanh(mix * 1.12) / 1.12

    raw_mix_wav = AUDIO_DIR / "raw_mix.wav"
    master_wav = AUDIO_DIR / "master_mix.wav"
    wavfile.write(str(raw_mix_wav), SR, np.clip(mix * 32767.0, -32768, 32767).astype(np.int16))

    print("[3/3] Loudness-normalizing master mix to -16 LUFS...")
    subprocess.run(
        [
            "ffmpeg",
            "-y",
            "-i",
            str(raw_mix_wav),
            "-af",
            "loudnorm=I=-16:TP=-1.5:LRA=9",
            "-ar",
            str(SR),
            "-ac",
            "2",
            "-c:a",
            "pcm_s16le",
            str(master_wav),
        ],
        check=True,
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
    )

    (AUDIO_DIR / "timeline.json").write_text(
        json.dumps({"total_sec": total_sec, "scenes": timeline}, ensure_ascii=False, indent=2),
        encoding="utf-8",
    )

    srt_lines = []
    for i, item in enumerate(timeline, start=1):
        srt_lines.append(
            f"{i}\n{format_srt_ts(item['vo_start'])} --> {format_srt_ts(item['vo_end'])}\n{item['subtitle']}\n"
        )
    (PROMO_DIR / "hex-aram-promo.srt").write_text("\n".join(srt_lines), encoding="utf-8", newline="\n")

    print(f"[OK] Generated {master_wav} ({total_sec:.2f}s, -16 LUFS) & timeline.json")
    for item in timeline:
        print(f"     Scene {item['index']} [{item['id']:11s}] {item['start']:5.2f}s - {item['end']:5.2f}s ({item['duration']:.2f}s)")


if __name__ == "__main__":
    main()

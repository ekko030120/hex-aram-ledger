#!/usr/bin/env python3
"""
海克斯大乱斗牧场账本 · 华为云服务器一键构建与安全部署脚本
============================================================
特性：
1. 仅在本地执行 `npm run build` 生成静态产物，绝不在 2C2G 华为云主机上跑 `npm install` 或 Vite 编译。
2. 仅上传 `dist/` + 零依赖 `server/*.mjs` + `deploy/` 编排文件至 `/data/projects/hex-aram-ledger`。
3. 严格保留云端既有房间数据目录 (`/data/projects/hex-aram-ledger/data`)，绝不影响宿主机上其它既有服务。
4. 仅监听 `127.0.0.1:8787`，配合既有 Cloudflare Tunnel (`cloudflared`) 或 Nginx 绑定公网域名。

用法示例：
  python deploy/deploy_huawei.py --public-origin https://hd.thewzy.com --dry-run
  python deploy/deploy_huawei.py --public-origin https://hd.thewzy.com
  python deploy/deploy_huawei.py --mode systemd --public-origin https://hd.thewzy.com
"""

from __future__ import annotations

import argparse
import io
import os
import re
import shlex
import subprocess
import sys
import tarfile
import tempfile
from pathlib import Path

if hasattr(sys.stdout, "reconfigure"):
    sys.stdout.reconfigure(encoding="utf-8", errors="replace")
if hasattr(sys.stderr, "reconfigure"):
    sys.stderr.reconfigure(encoding="utf-8", errors="replace")


PROJECT_ROOT = Path(__file__).resolve().parent.parent


def run_cmd(cmd: list[str], cwd: Path | None = None, check: bool = True) -> subprocess.CompletedProcess[str]:
    print(f"[CMD] {' '.join(cmd)}")
    return subprocess.run(cmd, cwd=str(cwd) if cwd else None, text=True, check=check)


def build_frontend_locally() -> None:
    npm_exe = "npm.cmd" if os.name == "nt" else "npm"
    print("[1/4] 本地构建前端静态产物 (npm run build)...")
    run_cmd([npm_exe, "run", "build"], cwd=PROJECT_ROOT)


def _add_lf_text_to_tar(tf: tarfile.TarFile, src: Path, arcname: str) -> None:
    """Adds a text/config file to the tarball with LF line endings and clean POSIX 0644 mode."""
    raw = src.read_bytes().replace(b"\r\n", b"\n")
    info = tarfile.TarInfo(name=arcname)
    info.size = len(raw)
    info.mode = 0o644
    info.mtime = int(src.stat().st_mtime)
    tf.addfile(info, io.BytesIO(raw))


def create_release_tarball(tar_path: Path) -> list[str]:
    dist_index = PROJECT_ROOT / "dist" / "index.html"
    if not dist_index.exists():
        raise FileNotFoundError(f"未找到前端构建产物 {dist_index}，请先执行 npm run build。")

    included: list[str] = []
    with tarfile.open(tar_path, "w:gz") as tf:
        for rel in (
            "server/index.mjs",
            "server/syncCore.mjs",
            "deploy/Dockerfile",
            "deploy/compose.yaml",
            "deploy/hex-aram-ledger.service",
            "deploy/.env.example",
            "deploy/nginx.conf.example",
        ):
            src = PROJECT_ROOT / rel
            if src.exists():
                arcname = src.name if rel in ("deploy/Dockerfile", "deploy/compose.yaml") else rel
                _add_lf_text_to_tar(tf, src, arcname)
                included.append(arcname)

        dist_dir = PROJECT_ROOT / "dist"
        for item in sorted(dist_dir.rglob("*")):
            if item.is_file():
                rel_arc = item.relative_to(PROJECT_ROOT).as_posix()
                tf.add(item, arcname=rel_arc)
                included.append(rel_arc)

        downloads_dir = PROJECT_ROOT / "downloads"
        if downloads_dir.is_dir():
            for item in sorted(downloads_dir.iterdir()):
                # Skip hidden / temp / backup leftovers (e.g. Go renames a running exe to "name.exe~")
                if (
                    item.is_file()
                    and not item.name.startswith(".")
                    and not item.name.endswith((".tmp", "~", ".bak", ".old"))
                ):
                    rel_arc = item.relative_to(PROJECT_ROOT).as_posix()
                    tf.add(item, arcname=rel_arc)
                    included.append(rel_arc)

    return included


def _validate_single_line(value: str, label: str) -> str:
    cleaned = value.strip()
    if any(ch in cleaned for ch in ("\r", "\n", "\0")):
        raise ValueError(f"{label} 不能包含换行或控制字符。")
    return cleaned


def build_remote_deploy_script(args: argparse.Namespace, remote_tar: str) -> str:
    remote_dir_raw = _validate_single_line(args.remote_dir, "--remote-dir")
    if not remote_dir_raw.startswith("/") or "|" in remote_dir_raw:
        raise ValueError("--remote-dir 必须是合法的 Linux 绝对路径且不能包含 '|'。")
    remote_dir = shlex.quote(remote_dir_raw)
    tar_q = shlex.quote(remote_tar)
    port = int(args.port)
    if port < 1 or port > 65535:
        raise ValueError("--port 必须在 1~65535 之间。")
    max_rooms = int(args.max_rooms)
    room_ttl_days = int(args.room_ttl_days)
    if max_rooms < 1 or room_ttl_days < 1:
        raise ValueError("--max-rooms 与 --room-ttl-days 必须大于等于 1。")

    public_origin = _validate_single_line(args.public_origin, "--public-origin").rstrip("/")
    if public_origin and not re.match(r"^https?://[^\s/$.?#].[^\s]*$", public_origin):
        raise ValueError("--public-origin 必须是合法的 http:// 或 https:// 域名。")
    node_image = _validate_single_line(args.node_image, "--node-image")
    if not node_image:
        raise ValueError("--node-image 不能为空。")

    env_lines = [
        f"PUBLIC_ORIGIN={public_origin}",
        f"HEX_ARAM_PORT={port}",
        f"NODE_IMAGE={node_image}",
        f"MAX_ROOMS={max_rooms}",
        f"ROOM_TTL_DAYS={room_ttl_days}",
        "SETTLED_ROOM_TTL_DAYS=7",
        "SSE_HEARTBEAT_MS=15000",
        "TZ=Asia/Shanghai",
    ]
    env_block = "\n".join(env_lines)

    if args.mode == "docker":
        start_block = f"""
chown -R 1000:1000 {remote_dir}/data
cd {remote_dir}
docker compose up -d --build
"""
    else:
        start_block = f"""
if ! command -v node >/dev/null 2>&1; then
  echo "[ERR] 宿主机未安装 node，请改用 --mode docker 或先在服务器安装 Node.js 20/22。" >&2
  exit 1
fi
NODE_BIN="$(command -v node)"
mkdir -p /etc/hex-aram-ledger
cat > /etc/hex-aram-ledger/app.env << 'ENVEOF'
{env_block}
HOST=127.0.0.1
PORT={port}
DEPLOY_MODE=cloud
TRUST_PROXY=true
SYNC_DATA_DIR={remote_dir_raw}/data
DOWNLOADS_DIR={remote_dir_raw}/downloads
ENVEOF
chmod 600 /etc/hex-aram-ledger/app.env
sed -e "s|/data/projects/hex-aram-ledger|{remote_dir_raw}|g" \\
    -e "s|/usr/bin/node|${{NODE_BIN}}|g" \\
    {remote_dir}/deploy/hex-aram-ledger.service > /etc/systemd/system/hex-aram-ledger.service
systemctl daemon-reload
systemctl enable hex-aram-ledger.service
systemctl restart hex-aram-ledger.service
"""

    return f"""set -euo pipefail
STAGE_DIR="$(mktemp -d /tmp/hex-aram-stage.XXXXXX)"
cleanup() {{
  rm -rf "$STAGE_DIR" {tar_q}
}}
trap cleanup EXIT

mkdir -p {remote_dir}/data {remote_dir}/downloads {remote_dir}/server {remote_dir}/deploy
tar -xzf {tar_q} -C "$STAGE_DIR"
cp -a "$STAGE_DIR/server/." {remote_dir}/server/
if [ -d "$STAGE_DIR/deploy" ]; then
  cp -a "$STAGE_DIR/deploy/." {remote_dir}/deploy/
fi
if [ -d "$STAGE_DIR/downloads" ]; then
  # Atomic per-file swap inside downloads dir (preserves Docker bind-mount inode,
  # zero 404/partial-download window, and updates release.json LAST after binaries are in place).
  STAGED_NAMES=""
  for f in "$STAGE_DIR/downloads"/*; do
    [ -f "$f" ] || continue
    bn="$(basename "$f")"
    STAGED_NAMES="$STAGED_NAMES|$bn|"
    cp -f "$f" {remote_dir}/downloads/".stage_$bn"
    chmod 0644 {remote_dir}/downloads/".stage_$bn"
  done
  for f in "$STAGE_DIR/downloads"/*; do
    [ -f "$f" ] || continue
    bn="$(basename "$f")"
    [ "$bn" = "release.json" ] && continue
    mv -f {remote_dir}/downloads/".stage_$bn" {remote_dir}/downloads/"$bn"
  done
  if [ -f {remote_dir}/downloads/.stage_release.json ]; then
    mv -f {remote_dir}/downloads/.stage_release.json {remote_dir}/downloads/release.json
  fi
  for existing in {remote_dir}/downloads/*; do
    [ -f "$existing" ] || continue
    ebn="$(basename "$existing")"
    case "$STAGED_NAMES" in
      *"|$ebn|"*) ;;
      *) rm -f "$existing" ;;
    esac
  done
fi
for topf in Dockerfile compose.yaml; do
  if [ -f "$STAGE_DIR/$topf" ]; then
    cp -f "$STAGE_DIR/$topf" {remote_dir}/"$topf"
  fi
done
rm -rf {remote_dir}/dist.new
mv "$STAGE_DIR/dist" {remote_dir}/dist.new
rm -rf {remote_dir}/dist.old
if [ -d {remote_dir}/dist ]; then
  mv {remote_dir}/dist {remote_dir}/dist.old
fi
mv {remote_dir}/dist.new {remote_dir}/dist
rm -rf {remote_dir}/dist.old

cat > {remote_dir}/.env << 'ENVEOF'
{env_block}
ENVEOF
chmod 600 {remote_dir}/.env
{start_block}
for _i in $(seq 1 15); do
  if curl -fsS http://127.0.0.1:{port}/api/health; then
    echo ""
    exit 0
  fi
  sleep 1
done
echo "[ERR] 健康检查超时: http://127.0.0.1:{port}/api/health" >&2
exit 1
"""


def parse_args(argv: list[str] | None = None) -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        description="将海克斯大乱斗多桌统计服务安全部署到华为云服务器 (仅监听 127.0.0.1)"
    )
    parser.add_argument(
        "--ssh-host",
        default="huawei",
        help="SSH 目标别名或 user@ip（默认读取 ~/.ssh/config 中的 huawei）",
    )
    parser.add_argument(
        "--remote-dir",
        default="/data/projects/hex-aram-ledger",
        help="华为云部署目录（默认 /data/projects/hex-aram-ledger）",
    )
    parser.add_argument(
        "--port",
        type=int,
        default=8787,
        help="宿主机回环监听端口 127.0.0.1:<port>（默认 8787）",
    )
    parser.add_argument(
        "--public-origin",
        default="",
        help="公网域名（如 https://hd.thewzy.com；留空则自动跟随反代请求头）",
    )
    parser.add_argument(
        "--mode",
        choices=("docker", "systemd"),
        default="docker",
        help="运行方式：docker（推荐，主机无需装 Node）或 systemd（需主机已装 Node 20+）",
    )
    parser.add_argument(
        "--node-image",
        default="node:22-alpine",
        help="Docker 基础镜像（国内可改用镜像源如 docker.m.daocloud.io/library/node:22-alpine）",
    )
    parser.add_argument("--max-rooms", type=int, default=500, help="最大并发桌数上限")
    parser.add_argument("--room-ttl-days", type=int, default=14, help="无活跃房间自动清理天数")
    parser.add_argument("--skip-build", action="store_true", help="跳过本地 npm run build")
    parser.add_argument(
        "--dry-run",
        action="store_true",
        help="仅打包校验并打印远程执行计划，不向华为云服务器发起任何变更",
    )
    return parser.parse_args(argv)


def main(argv: list[str] | None = None) -> int:
    args = parse_args(argv)
    if not args.skip_build:
        build_frontend_locally()

    with tempfile.TemporaryDirectory(prefix="hex_aram_release_") as tmpdir:
        tar_path = Path(tmpdir) / "hex-aram-ledger-release.tar.gz"
        print("[2/4] 打包零依赖云端发布包 (dist + server/*.mjs + deploy)...")
        files = create_release_tarball(tar_path)
        size_kb = tar_path.stat().st_size / 1024
        print(f"      已打包 {len(files)} 个文件，归档体积 {size_kb:.1f} KB")

        remote_tar = f"/tmp/hex-aram-ledger-release-{os.getpid()}.tar.gz"
        remote_script = build_remote_deploy_script(args, remote_tar)

        if args.dry_run:
            print("[DRY-RUN] 未连接服务器。将执行的远端部署脚本预览：")
            print("--------------------------------------------------")
            print(remote_script)
            print("--------------------------------------------------")
            return 0

        print(f"[3/4] 上传发布包至 {args.ssh_host}:{remote_tar} ...")
        run_cmd(["scp", str(tar_path), f"{args.ssh_host}:{remote_tar}"])

        print(f"[4/4] 在华为云服务器启动 {args.mode} 服务并验证 /api/health ...")
        # CRITICAL on Windows: pass LF-only UTF-8 bytes directly (never text=True, which converts \n -> \r\n
        # and breaks Linux `bash -s` on `set -euo pipefail\r`).
        script_bytes = remote_script.replace("\r\n", "\n").encode("utf-8")
        proc = subprocess.run(
            ["ssh", args.ssh_host, "bash", "-s"],
            input=script_bytes,
            check=False,
        )
        if proc.returncode != 0:
            print(f"[ERR] 远端部署失败，退出码 {proc.returncode}")
            return proc.returncode

        print("\n[OK] 华为云多桌统计服务部署并自检通过！")
        print(
            f"     下一步：在 Cloudflare Tunnel（或 Nginx）中将你的域名指向 http://127.0.0.1:{args.port}"
        )
        return 0


if __name__ == "__main__":
    raise SystemExit(main())

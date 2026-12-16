# 云服务器部署与公网域名接入指南

本方案适用于常规 2C2G Linux 云主机（如 Ubuntu 24.04），遵循独立目录规范（`/data/projects/`）与低资源占用、零裸端口暴露原则，**不改动也不影响**宿主机上其它既有服务。

---

## 1. 架构与资源预算

```text
各地玩家手机/电脑 (北京/上海/广州/成都...)
       │  HTTPS (自动 TLS + HTTP/2)
       ▼
公网域名 (例如 https://aram.example.com)
       │  Cloudflare Zero Trust Tunnel (cloudflared)
       │  或 Nginx HTTPS 反向代理
       ▼
云服务器 127.0.0.1:8787
       ▼
hex-aram-ledger (单进程零依赖 Node 22: SPA + 多桌 REST API + 实时 SSE)
  ├── RAM 上限: 192M (实际常驻 ~35~50 MB)
  ├── 持久化目录: /data/projects/hex-aram-ledger/data (每桌独立原子 JSON)
  ├── 隐私隔离: 默认私密桌仅凭 6 位房号/邀请链接进入；公开桌仅展示摘要卡片
  └── 安全保护: IP 限流、PIN 防爆破、房间上限 (500桌)、不活跃自动 TTL 清理
```

---

## 2. 一键部署至华为云（推荐 Docker 模式，无需在主机安装 Node）

在本地开发机 `hex-aram-ledger` 目录下执行：

```bash
# 先试跑检查打包体积与远端指令（不做任何远端修改）
python deploy/deploy_huawei.py --public-origin https://aram.example.com --dry-run

# 正式部署（自动本地编译 dist/，上传至 /data/projects/hex-aram-ledger，启动容器并校验 /api/health）
python deploy/deploy_huawei.py --public-origin https://aram.example.com
```

> 如国内拉取 `node:22-alpine` 较慢，可追加国内镜像源参数，例如：
> `python deploy/deploy_huawei.py --public-origin https://aram.example.com --node-image docker.m.daocloud.io/library/node:22-alpine`
>
> 注：容器以非 root 用户 `node` (UID `1000`) 运行，`deploy_huawei.py` 会自动对 `/data/projects/hex-aram-ledger/data` 执行 `chown -R 1000:1000`；若手动部署 Docker 请同步执行该授权，否则无法写入房间 JSON。

### 备选：原生 `systemd` 部署（若主机已安装 Node 20/22，RAM 占用更低约 35MB）

```bash
python deploy/deploy_huawei.py --mode systemd --public-origin https://aram.example.com
```

---

## 3. 绑定公网域名（二选一）

### 方式 A（推荐）：通过 Cloudflare Tunnel 接入

1. 打开 **Cloudflare Zero Trust Dashboard** → **Networks** → **Tunnels**。
2. 进入你的云主机已运行的 Tunnel。
3. 切换到 **Public Hostname** 标签页 → 点击 **Add a public hostname**：
   - **Subdomain**: `aram`（或你喜欢的子域名，如 `hex`）
   - **Domain**: `example.com`
   - **Service Type**: `HTTP`
   - **URL**: `127.0.0.1:8787`
4. 保存后 10 秒生效！无需开放华为云安全组 80/443 端口，无需额外安装 Nginx/Certbot，也无需多开进程。
5. 本服务已针对 Cloudflare Tunnel 做过专项适配：
   - 实时 SSE 每 15 秒发送保活心跳（避免 100s 空闲超时断连）且附带 `X-Accel-Buffering: no` 与 `Cache-Control: no-cache, no-transform`；
   - 自动识别 `CF-Connecting-IP` 与 `X-Forwarded-Proto` / `X-Forwarded-Host`，不会泄露 ECS 内网 VPC IP 或主机名；
   - Windows LCU 推送工具已设置合规 `User-Agent`，避免触发 Cloudflare Error 1010 拦截。

### 方式 B：已备案域名直连华为云（Nginx 反向代理）

参考 `deploy/nginx.conf.example`，重点保留 `/api/rooms/*/events` 路径的 `proxy_buffering off;` 与 `proxy_read_timeout 3600s;`。

---

## 4. 运维检查与数据备份

```bash
# 查看服务健康与当前在线多桌统计
curl -s http://127.0.0.1:8787/api/health

# 查看容器状态与资源占用（Docker 模式）
docker ps --filter name=hex-aram-ledger
docker stats --no-stream hex-aram-ledger

# 备份所有活跃/归档房间数据
tar -czf /data/backups/hex-aram-ledger_$(date +%Y%m%d).tar.gz -C /data/projects/hex-aram-ledger data
```

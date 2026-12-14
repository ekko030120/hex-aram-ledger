# 海克斯大乱斗 · 牧场账本 & 伤害局桌面助手 (Hex ARAM Ledger & Assistant)

[![License: MIT](https://img.shields.io/badge/License-MIT-d97757.svg)](LICENSE)
[![Release](https://img.shields.io/badge/Release-v2.0.0-5bb98c.svg)](https://github.com/ekko030120/hex-aram-ledger/releases/tag/v2.0.0)
[![Live Web](https://img.shields.io/badge/在线牧场账本-hd.thewzy.com-d8b56c.svg)](https://hd.thewzy.com)
[![Windows](https://img.shields.io/badge/Windows_64位-7.76_MB_免安装-3b82f6.svg)](https://hd.thewzy.com/downloads/HexAramAssistant.exe)

专为英雄联盟**极地大乱斗 / 海克斯大乱斗（ARAM）**熟人开黑打造的开源一体化神器：
- **网页端「海克斯牧场账本」**（[https://hd.thewzy.com](https://hd.thewzy.com)）：完整支持 **鸡 / 羊 / 牛 / 馒头** 牧场单位、**5 位数伤害算牛牛 & `21111` 神龙炸弹**、**跨局把挂大比分**、**中途下桌提前结清**、**Bitmask DP 全局最少次转账**与**公网多桌扫码实时联机**。
- **Windows 端「三标签自动抓伤害助手」**（`HexAramAssistant.exe`，仅 `7.76 MB` 纯 Go 单文件免安装）：**`对局 / 结算 / 总榜`** 一目了然，支持大厅自动同步、**`2+2+1` 单人双倍**、严格 **`>2/3` 系数投票**、**同刻度双层伤害占比条**、**暗/浅双主题**、**游戏内原生置顶 HUD** 与 **WeGame 免管理员自动抓伤害**，并可一键同步推送至云端牧场账本。

> **安全与开源声明**：Windows 助手严格仅调用 Riot 官方本机只读接口（LCU + `127.0.0.1:2999`），**零内存读取、零游戏修改、零注入**，全部源码采用 MIT 协议公开可审计。

---

## 一键下载与在线体验

| 入口 / 下载线路 | 地址 | 说明 |
| :--- | :--- | :--- |
| **在线牧场账本（公网多桌联机）** | [https://hd.thewzy.com](https://hd.thewzy.com) | 电脑/手机浏览器直接打开，扫码建桌实时 SSE 同步 |
| **Windows 助手官网直连（推荐）** | [HexAramAssistant.exe](https://hd.thewzy.com/downloads/HexAramAssistant.exe) | 华为云高速直连 · **`7.76 MB`**（~7.8 MB）· 免安装双击即用 · [SHA-256 校验](https://hd.thewzy.com/downloads/HexAramAssistant.exe.sha256) |
| **GitHub 加速镜像 1（ghfast）** | [ghfast.top/…/v2.0.0/HexAramAssistant.exe](https://ghfast.top/https://github.com/ekko030120/hex-aram-ledger/releases/download/v2.0.0/HexAramAssistant.exe) | 国内高速加速下载通道 |
| **GitHub 加速镜像 2（gh-proxy）** | [gh-proxy.com/…/v2.0.0/HexAramAssistant.exe](https://gh-proxy.com/https://github.com/ekko030120/hex-aram-ledger/releases/download/v2.0.0/HexAramAssistant.exe) | 备用国内加速通道 |
| **GitHub 官方 Release** | [v2.0.0 Release 页面](https://github.com/ekko030120/hex-aram-ledger/releases/tag/v2.0.0) | 原始归档与版本更新日志 |

- **当前版本 (`v2.0.0`) SHA-256**：`eae07f5645f45c69fc9f08ef76a7d333ce6bf28cd7a33b5c3f691cca9b3e6a98`
- **PowerShell 校验命令**：`Get-FileHash .\HexAramAssistant.exe -Algorithm SHA256`

---

## 界面一览

### 1. 海克斯牧场账本（Web 多桌联机 · 鸡/羊/牛/馒头 · 伤害算牛牛 · 最少转账）

| 牧场总账 · 鸡/羊/牛双显 + Bitmask DP 全局最少次转账 + 把挂大比分 | 5 位数伤害算牛牛 (`C(n,5)` & `21111` 神龙炸弹) + 尾数炸金花 |
| :---: | :---: |
| ![海克斯牧场账本结算与Bitmask DP最少转账](docs/screenshots/web-ranch-settlement.png) | ![5位数伤害算牛牛与21111神龙炸弹实验台](docs/screenshots/web-niuniu-dragon.png) |

### 2. 极简三标签 Windows 桌面助手（自动抓伤害 · 2+2+1 单人双倍 · 双层对比）

| 对局分组 · 暖炭灰暗色 (`2+2+1` C 组单人双倍) | 底部无遮挡抽屉 · 严格 `>2/3` 系数实时投票 |
| :---: | :---: |
| ![对局分组暗色](docs/screenshots/tab1-match-dark.png) | ![系数投票抽屉](docs/screenshots/tab1-vote-drawer.png) |

| 赛后秒结算 · 同刻度双层伤害占比条 | 今晚总榜 · 3 KPI 卡片 + 排名表 + 一键复制 |
| :---: | :---: |
| ![赛后双层伤害对比](docs/screenshots/tab2-settlement-bars.png) | ![今晚总榜](docs/screenshots/tab3-leaderboard.png) |

| 暖羊皮纸浅色主题（一键切换 + 三级原画背景） |
| :---: |
| ![暖羊皮纸浅色](docs/screenshots/tab1-match-light.png) |

---

## 核心特性

### 一、海克斯牧场账本（Web 端 · `https://hd.thewzy.com`）

1. **牧场单位体系（鸡 / 羊 / 牛 / 馒头）**：
   - 内置主播高额桌（`1鸡=100`、`1羊=10鸡`、`1牛=10羊`）、熟人娱乐桌（`1鸡=10`）等预设并支持自定义换算，右上角一键切换 **牧场 / 积分 / 双显** 模式。
   - 底层全链路采用整数分（`AMOUNT_SCALE`）精确运算，实时校验 **100% 严格零和平衡**，杜绝浮点分厘误差。
2. **5 位数伤害算牛牛 & `21111` 神龙炸弹**：
   - 支持 **4~7 位数伤害自动算牌**：6/7 位伤害自动枚举全部 `C(n, 5)` 组合挑出最强牌型，完整识别 **豹子+五小（五条 20×）**、**五小加炸（`21111` 神龙炸弹 15×）**、**炸弹牛**、**顺子牛**、**牛牛** 等牌型。
   - 支持「`0=10` 扑克口径」与「`0=0` 纯数字口径」、两两通比 `C(N,2)` / 庄闲制 / 最大通吃自由切换；附带 **伤害尾数炸金花**（末 3 位豹子/顺子/对子）与 **虚拟拼手气拆包模拟器**。
3. **全套海克斯开黑玩法 & 跨局把挂**：
   - 主盘支持 **4 抓 1 拼手气**、**保三 / 2 抓 2**、**212 楼层分组（3F 单人双倍）**、**10 人自定义 5v5**、**战犯 / 卧底** 与 **仅副盘**；支持输局 ×2、五杀赏金、禁炸海克斯违约罚款、观战买马与「主盘作废 · 把挂照结」。
   - **跨局把挂大比分**：自动记录宿敌 1v1 伤害/KDA/经济把挂大比分，独立入账不断档。
4. **中途下桌结清 & Bitmask DP 全局最少次转账**：
   - 有人中途先走？点击右侧 **「提前结清」** 自动结清离场并标记已下桌，余下车友继续开黑无缝衔接。
   - 局末采用 **精确状态压缩动态规划（Exact Bitmask DP）** 将多方应收应付化简为全局最少转账笔数，支持 **一键复制微信战报** 与 **生成高清结算战报图**。
5. **公网多桌联机 & 扫码实时同步**：
   - 建桌即生成 6 位房号与二维码，异地好友扫码入座或观战；基于 SSE 实时推送 + 心跳保活，支持 PIN 编辑口令与结算封账只读归档。

### 二、极简三标签 Windows 桌面助手（`HexAramAssistant.exe`）

1. **三标签极简布局，3 秒上手**：
   - **`对局`**：实时同步本机大厅成员（LCU WebSocket `lol-lobby/v2/lobby`），一键切换 **`2+2+1`（A 组 2 人 / B 组 2 人 / C 组 ×2 单人双倍）**、**`个人赛`**、**`十人自定义（5v5 蓝红阵营）`** 并随机抽签锁定。
   - **`结算`**：赛后瞬间自动抓取精准对英雄伤害，Hero 胜者横幅 + **同刻度双层横条**直观对比「原始伤害占比」vs「系数 / 单人双倍后最终计分占比」；自动识别 3 分钟提前重开（Remake），作废不计胜场且保留已通过个人系数。
   - **`总榜`**：3 张顶部 KPI 卡片（今晚有效局数 / 胜场领跑 / 单局最高伤害）+ 召唤师排名表 + 历史回看 + 一键复制战报。
2. **公平透明的个人系数投票（严格 `>2/3`）**：
   - `1.00×` ~ `5.00×` 整数百分位精确运算；非阻塞底部抽屉支持滑块、快捷预设与单人双倍综合倍率实时预览。
   - 门槛 `needed = floor(voters * 2 / 3) + 1`：房主自动赞成、非房主当事人自动回避、赞成上限不足 `>2/3` 时**提前自动否决**。
3. **高颜值双主题与三级客户端原画背景**：
   - **暖炭灰暗色 (`#262624` + `#D97757`)** 与 **暖羊皮纸浅色 (`#FAF9F5`)** 一键切换，窗口标题栏自动同步主题色。
   - 自动读取本机客户端个人资料背景原画，支持 **`柔和氛围` / `清晰原画` / `纯色极简`** 三档调节。
4. **管理抽屉进阶能力（主界面零干扰）**：
   - **原生 Win32 置顶悬浮窗 (HUD)**：无边框游戏角落实时查看选人楼层与赛后伤害。
   - **三禁海克斯自动检出**：赛后自动检出 `1025 俯冲轰炸`、`1310 小丑学院`、`2032 鲨鱼诱饵` 并高亮提示。
   - **WeGame 免管理员自动发现**：多路无子进程探测（`NtQueryInformationProcess` + `lockfile` 扫描 + `LeagueClientUx` 日志兜底），普通权限直连 WeGame 国服客户端；遇极端高权限隔离也可一键 UAC 重启恢复。
   - **一键直连云端牧场账本**：绑定 [https://hd.thewzy.com](https://hd.thewzy.com) 房号后赛后自动上报伤害，不绑定也可 100% 离线单机运行。

---

## 命令行快速体验（无需打开 LOL 客户端）

下载 `HexAramAssistant.exe` 后，即使未启动英雄联盟客户端也能立即体验完整三标签交互、投票与双层伤害对比：

```powershell
# 5 人 2+2+1 完整示例（含 4 局历史与单人双倍反超结算）
.\HexAramAssistant.exe --demo

# 个人赛 / 十人自定义 5v5 示例
.\HexAramAssistant.exe --demo-solo
.\HexAramAssistant.exe --demo-10

# 指定浅色主题 / 初始标签页 (0=对局, 1=结算, 2=总榜) / 原画背景档位 (0=柔和, 1=清晰, 2=纯色)
.\HexAramAssistant.exe --demo --light --tab 1 --backdrop-mode 0
```

---

## 目录结构

```text
hex-aram-ledger/
├── assistant/          # Windows 纯 Go 桌面助手 (LCU/LiveClient 只读发现 + 原生 Win32 WebView2 + 置顶 HUD)
├── src/                # React + TypeScript + Tailwind 网页端海克斯牧场账本 (牛牛/把挂/Bitmask DP/SSE)
├── server/             # 零依赖 Node.js 多桌云端同步后端 (REST + SSE + 原子 JSON 持久化)
├── companion/          # 轻量 Python LCU 伴侣脚本与单元测试
├── deploy/             # Docker / systemd / Nginx / 华为云一键部署脚本 (详见 deploy/DEPLOYMENT.md)
├── docs/screenshots/   # 2x Retina 桌面端与网页端高清截图
└── promo/              # B站 1080p 宣传视频与封面生成脚手架
```

---

## 从源码构建、测试与部署

```powershell
# 1. 运行 Go 桌面助手全量静态检查与单元测试，并编译单文件 exe + SHA-256
cd assistant
go vet ./...
go test -count=1 ./...
powershell -NoProfile -ExecutionPolicy Bypass -File .\build.ps1

# 2. 运行 Web 牧场账本与同步服务端全量检查、测试与构建
cd ..
npm install
npm run lint
npm run typecheck
npm test
npm run build

# 3. 运行 Python LCU 伴侣脚本单元测试
python -B -m unittest discover -s companion -v

# 4. 部署至云服务器并绑定公网域名（详见 deploy/DEPLOYMENT.md）
python deploy/deploy_huawei.py --public-origin https://hd.thewzy.com
```

---

## 开源协议

本项目基于 [MIT License](LICENSE) 开源，欢迎 Star、Issue 与 PR！

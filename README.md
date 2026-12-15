# 海克斯大乱斗 · 牧场账本 & 伤害局桌面助手 (Hex ARAM Ledger & Assistant)

[![License: MIT](https://img.shields.io/badge/License-MIT-d97757.svg)](LICENSE)
[![Release](https://img.shields.io/badge/Release-v2.3.0-5bb98c.svg)](https://github.com/ekko030120/hex-aram-ledger/releases/tag/v2.3.0)
[![Live Web](https://img.shields.io/badge/在线牧场账本-hd.thewzy.com-d8b56c.svg)](https://hd.thewzy.com)
[![Windows](https://img.shields.io/badge/Windows_10/11_64位-8.60_MB_免安装-3b82f6.svg)](https://hd.thewzy.com/downloads/HexAramAssistant.exe)
[![Bilibili](https://img.shields.io/badge/B站实机演示-BV1QzUFzxEwN-fb7299.svg)](https://www.bilibili.com/video/BV1QzUFzxEwN)

专为《英雄联盟》**极地大乱斗 / 海克斯大乱斗（ARAM）**熟人开黑打造的开源免费一体化工具：

- **网页端「海克斯牧场账本」**（[https://hd.thewzy.com](https://hd.thewzy.com) · 适配手机 / 平板 / 电脑 / 微信浏览器）：完整支持 **鸡 / 羊 / 牛 / 馒头** 牧场单位、**5 位数伤害算牛牛 & `21111` 神龙炸弹**、**跨局把挂大比分**、**中途下桌提前结清**、**Bitmask DP 全局最少次转账**、**公网多桌扫码实时联机**与**网页/桌面新版本自动提醒**。
- **Windows 端「三标签自动抓伤害助手」**（`HexAramAssistant.exe` · `v2.3.0` · 仅 `8.60 MB` 纯 Go 零依赖单文件免安装）：**`对局 / 结算 / 总榜`** 一目了然，支持**实时大厅与历史复盘彻底解耦**、**四级智能车友识别与单排防污染门禁**、**隔夜账本轻量提醒**、**自定义主播/好友昵称**、**`2+2+1` 单人双倍**、**`2+2` 场外独立把挂（几比几透明计算）**、**个人赛直接按个人排行（自动剥离路人并支持一键恢复）**、严格 **`>2/3` 系数投票**、**同刻度双层伤害占比条**、**暗/浅双主题**、**游戏内原生置顶 HUD**、**WeGame 免管理员自动抓伤害**与**内置自动检查更新 & 一键热替换重启**，自动适配各种屏幕分辨率/DPI/代理环境，也可一键推送至云端牧场账本。

> **安全与开源声明**：Windows 助手严格仅调用 Riot 官方本机只读接口（LCU + `127.0.0.1:2999`），**零内存读取、零游戏修改、零注入**，仅静态依赖系统 `kernel32.dll`（无需安装 Python / Node / .NET / WebView2），全部源码基于 MIT 协议公开可审计。

---

## 实机演示视频（B 站 1080p）

[![海克斯大乱斗牧场账本与桌面助手实机演示](promo/bilibili-cover.png)](https://www.bilibili.com/video/BV1QzUFzxEwN)

👉 点击封面或直接观看：[https://www.bilibili.com/video/BV1QzUFzxEwN](https://www.bilibili.com/video/BV1QzUFzxEwN)

---

## 一键下载与在线体验

| 入口 / 下载线路 | 地址 | 说明 |
| :--- | :--- | :--- |
| **在线牧场账本（公网多桌联机）** | [https://hd.thewzy.com](https://hd.thewzy.com) | 电脑 / 手机 / 微信打开即用，扫码建桌实时 SSE 同步 |
| **Windows 助手官网直连（推荐 · v2.3.0）** | [HexAramAssistant.exe](https://hd.thewzy.com/downloads/HexAramAssistant.exe) | 华为云高速直连（最新构建 v2.3.0 · 智能车队识别 + 内置自动更新）· **`8.60 MB`**（`9,020,416` bytes）· 免安装双击即用 · [SHA-256 校验](https://hd.thewzy.com/downloads/HexAramAssistant.exe.sha256) |
| **GitHub 加速镜像 1（gh-proxy）** | [gh-proxy.com/…/latest/HexAramAssistant.exe](https://gh-proxy.com/https://github.com/ekko030120/hex-aram-ledger/releases/latest/download/HexAramAssistant.exe) | 国内高速加速下载通道（自动指向最新 Release） |
| **GitHub 加速镜像 2（ghfast）** | [ghfast.top/…/latest/HexAramAssistant.exe](https://ghfast.top/https://github.com/ekko030120/hex-aram-ledger/releases/latest/download/HexAramAssistant.exe) | 备用国内加速通道 |
| **GitHub 官方 Release** | [GitHub Releases 最新版页面](https://github.com/ekko030120/hex-aram-ledger/releases/latest) | 原始归档与版本更新日志 |

- **官网直连最新构建（v2.3.0）SHA-256**：`a7984577fde60f4847247418db7ae00c5608bdf680abc40e3846efb6737294b4`
- **PowerShell 校验命令**：`Get-FileHash .\HexAramAssistant.exe -Algorithm SHA256`
- **旧版升级提示**：已安装 `v2.2.0` 的用户启动即可在桌面助手弹窗一键热更新至 `v2.3.0`；早期下载过 `v2.0.0` / `v2.1.x` 的用户请从上方「官网直连」重新下载覆盖运行一次（原有配置与战绩保存在系统数据目录中，不会丢失），升级后永久享有自动检查与一键热更新。

---

## 30 秒极速上手指南

### 场景 A：网页端多人联机记账（手机 / 电脑免安装）
1. 浏览器打开 **[https://hd.thewzy.com](https://hd.thewzy.com)**，点击 **「一键开桌并生成邀请链接」**。
2. 点击 **「复制邀请」** 或 **「二维码」** 发到微信群，队友用手机或电脑打开即可实时同步上桌。
3. 每局在 **「记一局」** 填入伤害（支持截图 OCR 识别或桌面助手自动推送），散场切到 **「结算」** 查看 **Bitmask DP 全局最少次转账**，一键复制微信战报或生成战报图。

### 场景 B：Windows 桌面端自动抓伤害（下载双击即用）
1. 下载 **[HexAramAssistant.exe](https://hd.thewzy.com/downloads/HexAramAssistant.exe)**（任意中文/英文路径均可，无需解压与安装），直接双击启动。
2. 英雄联盟（国服 WeGame / 外服 Riot 客户端）进大厅后自动同步名单（支持点击 `✏️` 自定义主播/好友昵称，4 人匹配路人可一键排除）；选择 **`2+2+1`** / **`2+2`**（支持场外把挂与几比几透明计算） / **`个人赛`**（结算直接按个人排行） / **`十人自定义`**，需要调整个人倍率时点击 **「调系数」** 发起严格 `>2/3` 投票。
3. 对局结束瞬间自动抓取精准对英雄伤害并展示双层占比条与今晚总榜；如需和手机端牧场账本联动，点右上角 **「管理」** 填入云端 6 位房号即可自动推送（不绑定亦可 100% 离线单机使用）。

### 场景 C：电脑助手 + 网页一起用（开黑推荐，点什么网页就跟什么）
1. 网页开桌拿到 6 位房号；电脑助手右上角 **「管理 → 云端多设备同步」** 填房号点 **「连接同步」**（或在网页 **「记一局 → 桌面助手 · LCU 自动推数」** 里点 **「一键拉起并绑定」**）。
2. 在助手里点 **`2+2+1`** / **`2+2`** / **`个人赛`** / **`十人自定义`**、点 **「重新抽签」**：网页 **「记一局」** 顶部立刻显示同样的模式和分组，本局自动跟随（助手选 `2+2`，网页就是 `212 / 2v2`，场外把挂的人不计主盘）。
3. 每局结束，助手把伤害连同分组、个人系数一起推到网页，弹窗里点 **「确认填入本局」** 即可，排到的路人自动跳过；网页显示的胜方与助手判定一致。

---

## 界面一览

### 1. 海克斯牧场账本（Web 手机/电脑多桌联机 · 鸡/羊/牛/馒头 · 伤害算牛牛 · 最少转账）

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

1. **全终端响应式适配（手机 / 平板 / 电脑）**：
   - 紧凑自适应顶栏与防 iOS 输入框自动放大优化，兼容 Safari / Chrome / Edge 及微信内置浏览器；内置剪贴板降级复制策略，确保手机端与局域网 HTTP 环境一键复制战报/链接可用。
2. **牧场单位体系（鸡 / 羊 / 牛 / 馒头）**：
   - 内置主播高额桌（`1鸡=100`、`1羊=10鸡`、`1牛=10羊`）、熟人娱乐桌（`1鸡=10`）等预设并支持自定义换算，右上角一键切换 **牧场 / 积分 / 双显** 模式。
   - 底层全链路采用整数分（`AMOUNT_SCALE`）精确运算，实时校验 **100% 严格零和平衡**，杜绝浮点分厘误差。
3. **5 位数伤害算牛牛 & `21111` 神龙炸弹**：
   - 支持 **4~7 位数伤害自动算牌**：6/7 位伤害自动枚举全部 `C(n, 5)` 组合挑出最强牌型，完整识别 **豹子+五小（五条 20×）**、**五小加炸（`21111` 神龙炸弹 15×）**、**炸弹牛**、**顺子牛**、**牛牛** 等牌型。
   - 支持「`0=10` 扑克口径」与「`0=0` 纯数字口径」、两两通比 `C(N,2)` / 庄闲制 / 最大通吃自由切换；附带 **伤害尾数炸金花**（末 3 位豹子/顺子/对子）与 **虚拟拼手气拆包模拟器**。
4. **全套海克斯开黑玩法 & 跨局把挂**：
   - 主盘支持 **4 抓 1 拼手气**、**保三 / 2 抓 2**、**212 楼层分组（3F 单人双倍）**、**10 人自定义 5v5**、**战犯 / 卧底** 与 **仅副盘**；支持输局 ×2、五杀赏金、禁炸海克斯违约罚款、观战买马与「主盘作废 · 把挂照结」。
   - **跨局把挂大比分 & 场外把挂**：支持 2+2 场外把挂位（不计主盘）、自定义伤害比与筹码赔率比（几比几透明公式预览）及跨局宿敌大比分。
5. **中途下桌结清 & Bitmask DP 全局最少次转账**：
   - 有人中途先走？点击右侧 **「提前结清」** 自动结清离场并标记已下桌，余下车友继续开黑无缝衔接。
   - 局末采用 **精确状态压缩动态规划（Exact Bitmask DP）** 将多方应收应付化简为全局最少转账笔数，支持 **一键复制微信战报** 与 **生成高清结算战报图**。
6. **公网多桌联机 & 扫码实时同步**：
   - 建桌即生成 6 位房号与二维码，异地好友扫码入座或观战；基于 SSE 实时推送 + 心跳保活，支持 PIN 编辑口令与结算封账只读归档。

### 二、极简三标签 Windows 桌面助手（`HexAramAssistant.exe`）

1. **三标签极简布局，3 秒上手**：
   - **`对局`**：实时同步本机大厅成员（LCU WebSocket `lol-lobby/v2/lobby`），支持一键自定义主播/好友昵称（持久化且不被选人/局中英雄名顶替）与 4 人开黑一键排除路人；一键切换 **`2+2+1`（A 组 2 人 / B 组 2 人 / C 组 ×2 单人双倍）**、**`2+2`（A/B 组 2v2 + 场外把挂位）**、**`个人赛`（不分组）**、**`十人自定义（5v5 蓝红阵营）`**；下方内置 **独立把挂（1v1 单挑）**，不限分组自由指定对手并明晰写清 **几比几** 计算公式。
   - **`结算`**：赛后瞬间自动抓取精准对英雄伤害，**个人赛直接按个人 `#1 ~ #N` 独立排行**（支持赛后一键「路人重算」），分组模式展示 Hero 胜者横幅 + **同刻度双层横条** + 场外把挂成员 + 每条独立把挂的 **几比几完整算式**；自动识别 3 分钟提前重开（Remake），作废不计胜场且保留已通过个人系数。
   - **`总榜`**：3 张顶部 KPI 卡片（今晚有效局数 / 胜场领跑 / 单局最高伤害）+ 召唤师排名表 + **今晚独立把挂战绩（几比几累计）** + 历史回看 + 一键复制战报。
2. **公平透明的个人系数投票（严格 `>2/3`）**：
   - `1.00×` ~ `5.00×` 整数百分位精确运算；非阻塞底部抽屉支持滑块、快捷预设与单人双倍综合倍率实时预览。
   - 门槛 `needed = floor(voters * 2 / 3) + 1`：房主自动赞成、非房主当事人自动回避、赞成上限不足 `>2/3` 时**提前自动否决**。
3. **跨机器 / 多屏 / 高分屏 / 代理环境全面适配**：
   - **零运行库依赖**：纯 Go 静态编译（`CGO_ENABLED=0`，仅静态链接 `kernel32.dll`），自动探测本机 Edge / Chrome / Brave（含注册表自定义安装盘路径）并以独立应用窗口打开，未装 Chromium 时平滑回退系统默认浏览器。
   - **屏幕与 DPI 自适应**：启动时根据主屏工作区与 DPI 自动计算不遮挡任务栏的窗口尺寸；顶栏与抽屉支持窄屏/分屏自适应；原生 Win32 置顶 HUD 支持 `PerMonitorV2` 与 `WM_DPICHANGED` 跨屏平滑缩放。
   - **代理与加速器隔离**：本机 UI 窗口与 LCU / LiveClient 回环接口强制绕过系统代理，无视 Clash / v2rayN / 游戏加速器或残留失效代理；云端推送完整解析超长 Windows `ProxyOverride` 规则并支持 HTTP/SOCKS5 系统代理，遇失效/黑洞代理时快速直连兜底。
   - **WeGame / Riot 文件锁与中文路径兼容**：通过 Windows 原生 `FILE_SHARE_DELETE` 共享读取 `lockfile` 与活跃日志（避免 `ERROR_SHARING_VIOLATION`），支持任意中文/空格路径与中文 Windows 用户名；重复双击自动唤起已有实例不重复占端口。
4. **管理抽屉进阶能力（主界面零干扰）**：
   - **原生 Win32 置顶悬浮窗 (HUD)**：无边框游戏角落实时查看选人楼层与赛后伤害。
   - **三禁海克斯自动检出**：赛后自动检出 `1025 俯冲轰炸`、`1310 小丑学院`、`2032 鲨鱼诱饵` 并高亮提示。
   - **WeGame 免管理员自动发现**：多路无子进程探测（`NtQueryInformationProcess` + `lockfile` 扫描 + `LeagueClientUx` 日志兜底），普通权限直连 WeGame 国服客户端；遇极端高权限隔离也可一键 UAC 重启恢复。
   - **一键直连云端牧场账本**：绑定 [https://hd.thewzy.com](https://hd.thewzy.com) 房号后赛后自动上报伤害，不绑定也可 100% 离线单机运行。
   - **内置自动检查与一键热更新（v2.2.0+）**：启动及后台定时检测新版本，发现新版自动弹窗（最小化到托盘时同步弹出系统托盘通知），点击「立即一键更新并重启」即可自动下载、严格校验 SHA-256 与 PE 文件头、原地原子替换并无缝重启（任意中文/空格路径兼容，失败自动回滚，并自动清理 `.old` 备份）；也可在弹窗或管理抽屉开启「空闲时自动更新」，对局/选人/投票中自动延后绝不打断游戏。
5. **智能车队识别、实时大厅解耦与单排防污染（v2.3.0+）**：
   - **实时大厅与历史复盘彻底解耦**：「对局」页永远只如实反映当前客户端真实房间（退房/1 人独坐大厅不再残留上次历史战绩名单）；一个人坐在大厅即可直接在「结算」页原地补挂把挂/挂包、切换模式重算、一键恢复被排除路人或删除单局。
   - **四级只读车友识别（零陌生路人战绩查询）**：综合开排前实时大厅成员铁证、对局会话同队分组、官方只读好友列表/本地熟人簿与本人近 20 局低并发共现缓存，自动区分开黑车队、十人自定义、疑似连排与纯单排，自动剥离补位路人并完整保留其原始伤害支持一键恢复。
   - **单排防污染门禁 & 隔夜账本提醒**：纯单排路人局默认同时拦截本地自动入账、云端战绩推送与云端局内实时状态（仅本机 HUD 显示，不打扰好友共用房间；管理抽屉可按需开启「单排也自动记账」）；跨自然日启动检测到昨日遗留账本时，顶部弹出轻量提示条一键选择继续沿用或开启今晚新局。

---

## 命令行快速体验（无需打开 LOL 客户端）

下载 `HexAramAssistant.exe` 后，即使未启动英雄联盟客户端也能立即体验完整三标签交互、投票与双层伤害对比（也可以直接在主界面右上角「管理」抽屉点击示例按钮）：

```powershell
# 5 人 2+2+1 完整示例（含 4 局历史与单人双倍反超结算）
.\HexAramAssistant.exe --demo

# 2+2 + 场外独立把挂（几比几透明计算） / 4人个人赛(+1路人排除) / 十人自定义 5v5 示例
.\HexAramAssistant.exe --demo-22
.\HexAramAssistant.exe --demo-solo
.\HexAramAssistant.exe --demo-10

# 指定浅色主题 / 初始标签页 (0=对局, 1=结算, 2=总榜) / 原画背景档位 (0=柔和, 1=清晰, 2=纯色)
.\HexAramAssistant.exe --demo --light --tab 1 --backdrop-mode 0
```

---

## 常见问题（FAQ）

<details>
<summary><strong>1. Windows 弹出「Windows 已保护你的电脑（SmartScreen）」怎么办？</strong></summary>

本工具为个人免费开源项目，未购买商业 EV 代码签名证书，首次运行新版本 `.exe` 时 Windows Defender SmartScreen 可能会提示「未知发布者」。
- 你可以点击 **「更多信息」→「仍要运行」** 放行；
- 也可以使用 PowerShell 执行 `Get-FileHash .\HexAramAssistant.exe -Algorithm SHA256` 核对上方官方 SHA-256，或直接按下方说明从源码自行编译。
</details>

<details>
<summary><strong>2. 国服 WeGame 启动游戏时提示需要管理员权限？</strong></summary>

助手默认优先通过只读日志与本地 `lockfile` 免管理员直连 WeGame；仅当 WeGame 以高权限运行且 `lockfile` 为空/不可读时，顶栏会弹出黄色提示条，点击 **「管理员重启」** 并在系统 UAC 窗口点「是」即可恢复自动同步。
</details>

<details>
<summary><strong>3. 开了梯子 / Clash / v2rayN / 游戏加速器会不会连不上？</strong></summary>

不会。桌面助手的本地控制窗口与 LOL 本机接口（LCU + `127.0.0.1:2999`）均强制直连本机回环并禁用代理；向 `https://hd.thewzy.com` 推送云端战绩时会自动遵守系统 `ProxyOverride` 并在失效代理下自动切换直连重试。
</details>

<details>
<summary><strong>4. 为什么游戏内原生置顶 HUD 没显示在游戏画面上方？</strong></summary>

请将《英雄联盟》游戏内「视频 → 窗口模式」设为 **「无边框」**（独占全屏模式会遮挡所有系统级置顶悬浮窗）。拖动 HUD 任意空白处即可自由调整角落位置。
</details>

<details>
<summary><strong>5. 助手里的名单什么时候跟着客户端大厅变？</strong></summary>

大厅里有人进出（或自定义房间换队）时，名单自动跟随大厅；你在助手里手动加 / 删的人会一直保留，直到大厅成员变化。看「示例数据」时不会被大厅打断，点 **「退出示例」** 或开始真实对局会自动回到真实名单。
</details>

<details>
<summary><strong>6. 哪些对局会被计入？打了别的模式会不会被算进去？</strong></summary>

只计入 **极地大乱斗** 和 **海克斯大乱斗**（匹配、海克斯巅峰赛、冠军杯赛，以及嚎哭深渊上的自定义房间）。召唤师峡谷（包括峡谷自定义 5v5 内战）、斗魂竞技场、无限火力、云顶之弈、人机、大乱斗 1v1 等 **一律不计入**：不显示实时数据、不推送到网页、赛后也不结算，助手里会提示「这局是 XX，不是大乱斗」。在别的模式的大厅里，名单也不会跟着变，切回大乱斗大厅后自动恢复同步。
</details>

<details>
<summary><strong>7. 把挂与单局挂包在哪挂？已结算的对局怎么切换 2+2+1 / 个人赛？</strong></summary>

- **桌面助手**：在 **「对局」** 页顶部点 **「⚔️ 把挂 / 挂包」** 或任意玩家行末的 **「挂」**，即可选择 **持续把挂**（每局自动结算并累计今晚比分）或 **单局挂包**（只算下一局，打完自动停用），自由设置几比几伤害比；在 **「结算」** 页顶部可直接一键切换本局结算方式（`2+2+1` / `2+2` / `个人赛` / `十人自定义`）并重算总榜，也可点 **「导入近期战绩」** 从当前登录账号的近期大乱斗记录里挑选任意局导入。
- **网页牧场账本**：在 **「记一局」** 玩家表下方常驻 **「⚔️ 把挂 / 挂包」** 按钮，点开即可添加跨局 **持续把挂** 或本局 **单局挂包 1v1 / 1v4 围剿包**。
</details>

<details>
<summary><strong>8. 桌面助手和网页端怎么自动更新？以前下过旧版怎么办？</strong></summary>

- **以前下载过 `v2.0.0` / `v2.1.x` 旧版**：旧版程序尚未内置更新器，请前往 **[https://hd.thewzy.com](https://hd.thewzy.com)** 或点击上方「官网直连」重新下载 `HexAramAssistant.exe`（`v2.2.0`）覆盖原文件运行一次（配置与今晚记录保存在 `%LOCALAPPDATA%\HexAramAssistant`，覆盖完全不丢数据）；此外，如果房间里连入了旧版桌面助手，网页端也会自动弹窗提醒升级。
- **使用 `v2.2.0` 及以上版本**：启动后自动检查新版本并在桌面弹窗，点击 **「立即一键更新并重启」** 即可自动完成下载、SHA-256 完整性校验、原地热替换与重启（无需手动再下文件）；也可以勾选 **「空闲时自动更新」**，以后非对局空闲时自动升级到最新版。
- **网页端**：服务发布新版本后，已打开的电脑/手机网页顶部会自动出现「网页端已发布新版本，点击刷新」提示条，一键刷新即可生效。
</details>

---

## 目录结构

```text
hex-aram-ledger/
├── assistant/          # Windows 纯 Go 零依赖桌面助手 (LCU/LiveClient 只读发现 + 独立应用窗口 + 原生 Win32 置顶 HUD)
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

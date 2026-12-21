# 免责声明与合规说明 / Disclaimer & Compliance Notice

> **重要提示**：在下载、编译、部署、访问或运行 **海克斯大乱斗牧场算分 & 桌面助手 (Hex ARAM Assistant)**（含网页端、Windows 桌面端、开源源代码、同步服务端及配套文档，以下统称“本软件”）前，**请您务必仔细阅读并充分理解本声明，尤其是以加粗字体标识的免责与责任限制条款**。您下载、运行或继续使用本软件的行为，即视为您已阅读、理解并同意接受本声明的全部内容；如您不同意其中任何条款，请立即停止使用并删除相关文件。

---

## 一、项目定位与非官方声明

1. 本软件为个人发起、基于 [MIT License](LICENSE) 开源发布的免费非商业社区工具，仅用于为《英雄联盟》极地大乱斗 / 海克斯大乱斗玩家提供对局伤害数据统计、历史战绩复盘、好友间纯虚拟趣味计分及可选的多设备只读看板同步。
2. **本软件并非 Riot Games（拳头游戏）或腾讯游戏（Tencent Games）官方出品，未获得其任何形式的认可、赞助、授权或技术支持，亦不代表上述机构或任何官方管理人员的观点或立场。**
3. 《英雄联盟》（*League of Legends*）及本地客户端接口中展示的英雄名称、图标、头像与皮肤原画等美术资源，其著作权、商标权及其他知识产权均归 Riot Games, Inc. 及其关联方所有。本项目仅在免费、非商业社区用途范围内遵循 Riot Games《Legal Jibber Jabber》政策及第三方开发者规范调用并展示本机已存在资源。

---

## 二、技术实现边界与风险提示

1. **本地只读接口**：Windows 桌面端严格仅向本机回环地址（`127.0.0.1`）发起只读 `GET` 请求与只读事件订阅，用于读取客户端本地接口（LCU）及 Riot 官方 Live Client Data API（`127.0.0.1:2999`）的当前登录账号大厅与大乱斗对局公开统计信息。**本软件仅读取当前登录账号自身大厅、好友列表与本人近期大乱斗对局记录，不查询陌生玩家战绩，不穿透客户端匿名机制。**
2. **非侵入式设计披露**：
   - 本软件通过 Windows 共享只读方式（`FILE_SHARE_DELETE`）读取本地状态文件，并只读查询本机游戏安装路径注册表项与 `RiotClientInstalls.json`；
   - 必要时仅申请最低进程信息查询权限（`PROCESS_QUERY_LIMITED_INFORMATION`）通过 `NtQueryInformationProcess`（或在兼容场景下通过只读 `Get-CimInstance` 命令）读取 `LeagueClientUx.exe` 启动参数以建立本机只读连接；
   - 正常启动时会在当前用户注册表路径（`HKCU\Software\Classes\hexaram`）注册自定义本地协议以便一键唤起（无需管理员权限；仅在用户主动点击操作时才触发系统 UAC 提权以适配高权限客户端）；
   - 可选悬浮看板（HUD）为独立系统顶层窗口，仅展示当前游戏计分板公开信息（其中展示全部 10 名玩家选项仅用于 10 人自定义内战）；
   - **本软件不对游戏进程执行任何写入或干扰、不修改或替换任何客户端文件、不拦截或改动网络通信、不提供任何自动操作、敌方技能冷却计时或破坏竞技公平的功能。**
3. **非绝对担保提示（请重点阅读）**：**鉴于 LCU 属于客户端内部本地接口（并非官方长期承诺提供技术支持的稳定 API），且游戏客户端、运营规则及安全检测机制可能随时更新，开发者无法对本软件在未来版本中的兼容性、稳定性，或因使用第三方工具可能引发的任何账号状态变化作出绝对保证。请您在充分了解上述风险的前提下自主决定是否使用，并自行承担相应风险。**

---

## 三、纯虚拟统计属性与合法使用约束

1. **纯虚拟统计符号**：**本软件内展示的全部伤害数值、系数换算、自定义计数单位（如分 / 鸡 / 羊 / 牛等）及分值汇总结果，均为好友间娱乐复盘使用的纯虚拟统计符号，不具备任何现实财产价值、货币等价属性或兑换功能，亦不构成任何现实财产凭证或商业结算工具。**
2. **严格遵守法律法规与游戏规则**：**任何个人或组织均不得将本软件（含源代码、官方构建产物、在线同步服务或任何二次修改/部署版本）用于任何违反所在国家或地区法律法规、违背社会公序良俗、侵害他人合法权益，或违反《英雄联盟》用户协议及游戏公平原则的用途。**
3. **使用者与二次分发者责任自负**：**因使用者违反上述约束、不当使用、恶意滥用本软件，或任何第三方擅自对本软件进行修改、二次打包、商业化运营、自行架设服务所引发的一切法律责任、行政处罚、民事纠纷、账号状态异常及其他任何直接或间接损失，均由对应使用者或二次分发者自行承担，本项目作者及所有贡献者不承担任何责任。**

---

## 四、网络通信、本地存储与公网同步服务说明

1. **本地数据存储与隐私最小化**：Windows 桌面端的配置与历史统计数据默认仅保存在本机用户数据目录（`%LOCALAPPDATA%\HexAramAssistant`），默认本机多账号共用同一份本地统计记录（亦可在「管理」中按需开启按登录账号隔离存储），**不收集、不存储、不上传您的游戏账号密码或客户端认证凭据**。不绑定在线房号时，全部对局与统计数据均仅保留于本机。
2. **默认版本检查与可选云端同步**：
   - **默认可关闭的版本检查**：桌面端正常启动时默认会向官方发布接口（`https://hd.thewzy.com/api/release`）及开源镜像渠道发起轻量的版本号检查（**不携带任何游戏账号、战绩或个人数据**），用户可随时在「管理 → 版本与自动更新」中取消勾选关闭，或通过 `--no-auto-update` 参数完全禁用；
   - **可选云端房间同步**：仅当用户主动创建或绑定 6 位房间码时，软件才会与在线同步服务（默认 `https://hd.thewzy.com`）通信，用于在好友多设备间同步大乱斗看板数据。在线房间设有自动过期清理机制（默认活跃房间 14 天、已归档房间 7 天自动清理），用户亦可随时手动删除房间。
3. **公网同步服务与用户输入内容（UGC）规范**：
   - `https://hd.thewzy.com` 为本项目提供的免费非商业演示与协作同步服务，按“现状与可用”提供，维护者保留随时调整、暂停或终止公网同步服务的权利，且不对数据过期或服务中断承担赔偿责任；
   - **严禁在房间名称、玩家昵称、自定义备注等任何可输入字段中填写违反法律法规、违背公序良俗、侵犯他人权益的内容或个人敏感隐私信息。维护者有权在发现或接到反馈后，不经事先通知直接删除违规房间与数据。**

---

## 五、开源免责（按原样提供）与官方来源界定

1. **按原样提供（AS IS）**：依据 [MIT License](LICENSE)，本软件严格“按原样”提供，不附带任何明示或暗示的担保（包括但不限于适销性、特定用途适用性、数据绝对准确性、持续可用性及不侵权的担保）。**在适用法律允许的最大范围内，本项目作者及所有贡献者不对因使用、无法使用、不当使用或恶意滥用本软件而导致的任何直接、间接、偶然、特殊或后果性损害承担任何责任。**
2. **官方发布来源界定**：本项目维护者仅对官方 GitHub 仓库（`https://github.com/ekko030120/hex-aram-ledger`）原始源代码及与官方公开 SHA-256 校验值一致的官方构建产物负责。对于任何非官方渠道传播、第三方擅自修改、重新编译、魔改打包或托管部署的版本，其行为与后果均由对应分发者与使用者自行承担。

---

## 六、致游戏官方与权利人

本项目始终尊重 Riot Games、腾讯游戏及所有相关权利人的知识产权与游戏生态规范。**如贵方认为本项目的任何功能、展示内容、公开服务或文档表述对游戏生态造成困扰或存在不妥之处，请通过官方仓库 GitHub Issues（[https://github.com/ekko030120/hex-aram-ledger/issues](https://github.com/ekko030120/hex-aram-ledger/issues)）告知，维护者将在第一时间核实并积极配合调整、整改或下架处理。**

---

## English Legal Notice & Compliance Terms

### 1. Riot Games Legal Boilerplate

- **Product & Trademark Notice (Riot Developer Portal General Policies)**:
  > **Hex ARAM Assistant** isn't endorsed by Riot Games and doesn't reflect the views or opinions of Riot Games or anyone officially involved in producing or managing Riot Games properties. Riot Games, and all associated properties are trademarks or registered trademarks of Riot Games, Inc.
- **Community Assets Notice (Riot Legal Jibber Jabber)**:
  > **Hex ARAM Assistant** was created under Riot Games' "Legal Jibber Jabber" policy using assets owned by Riot Games. Riot Games does not endorse or sponsor this project.

### 2. Read-Only Technical Scope & Risk Notice

- This project is a free, MIT-licensed community utility for *League of Legends* ARAM / Hextech ARAM damage statistics and casual virtual score tracking among friends.
- The desktop application performs strictly **read-only** local loopback (`127.0.0.1`) `GET` requests and event subscriptions against the local League Client interface (LCU) and Riot's official Live Client Data API (`127.0.0.1:2999`). It only reads the signed-in summoner's own lobby, friends list, and recent ARAM match data, uses read-only registry/install-path lookups and per-user `HKCU\Software\Classes\hexaram` protocol registration, and offers an optional standalone HUD showing public scoreboard statistics only. It does **not** look up strangers' match histories, de-anonymize champion select, modify client files, interfere with game processes, automate gameplay, or provide unfair competitive advantages.
- **Notice of Risk**: The local LCU interface is not officially supported by Riot Developer Relations and may change without notice. Future game client or security updates may affect compatibility or account standing. **Users assume all risks associated with running third-party software.**

### 3. Virtual Statistics Only, Public Sync Service & User Responsibility

- **Purely Virtual Numbers**: All damage stats, multipliers, custom units, and score summaries displayed by this software are purely virtual statistical records with **no real-world property value** and **no commercial exchange or financial settlement functionality**.
- **Lawful Use & Sole Liability**: Users must strictly comply with all applicable laws, regulations, and *League of Legends* Terms of Service. **Any legal liability, administrative penalties, disputes, account restrictions, or damages arising from improper use, unlawful use, malicious misuse, or unauthorized modification/redistribution are solely the responsibility of the corresponding user or redistributor.**
- **Optional Cloud Sync & UGC**: Desktop match data stays local by default (startup checks lightweight version metadata only, which can be disabled in Settings or via `--no-auto-update`). Cloud room sync (`https://hd.thewzy.com`) is optional, provided free on a best-effort basis with automatic TTL cleanup (14 days active / 7 days archived). Users must not enter unlawful content or sensitive personal data in room names, nicknames, or notes; non-compliant rooms may be removed without notice.

### 4. Warranty Disclaimer (AS IS) & Official Source Boundary

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE, AND NONINFRINGEMENT. **TO THE MAXIMUM EXTENT PERMITTED BY APPLICABLE LAW, THE AUTHORS AND CONTRIBUTORS MAKE NO WARRANTIES RESPECTING ANY HARM THAT MAY BE CAUSED BY IMPROPER OR MALICIOUS USE OF THIS SOFTWARE, AND IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES, OR OTHER LIABILITY ARISING FROM, OUT OF, OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.** Maintainers are solely responsible for the official source code at `https://github.com/ekko030120/hex-aram-ledger` and official builds matching the published SHA-256 checksums.

### 5. Rights Holder Contact

If Riot Games, Tencent Games, or any rights holder has concerns regarding this project, please open an issue at **[https://github.com/ekko030120/hex-aram-ledger/issues](https://github.com/ekko030120/hex-aram-ledger/issues)**. We will promptly review and cooperate to modify or take down the relevant content.

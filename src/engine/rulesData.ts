import { AMOUNT_SCALE, MainMode, MetricType, RuleSnapshot } from './types';

export interface RuleDocItem {
  id: string;
  dimension:
    | 'currency'
    | 'main_mode'
    | 'side_pot'
    | 'variant'
    | 'metric'
    | 'bounty_discipline'
    | 'void_audit';
  dimensionLabel: string;
  title: string;
  aliases: string[];
  playerCount: string;
  summary: string;
  details: string[];
  example?: string;
  tags: string[];
  quickApply?: {
    label: string;
    patch: Partial<{
      mode: MainMode;
      metricType: MetricType;
      grab1PayoutStyle: RuleSnapshot['main']['grab1PayoutStyle'];
      grab2Variant: RuleSnapshot['main']['grab2Variant'];
      custom10pVariant: RuleSnapshot['main']['custom10pVariant'];
      enableNiuniu: boolean;
      enableJinhua: boolean;
      enableDamageDiff: boolean;
      variantTag: string;
      killPenaltyPerKill: number;
    }>;
  };
}

export const RULE_DIMENSIONS: Array<{
  key: RuleDocItem['dimension'] | 'all';
  label: string;
  badge: string;
}> = [
  { key: 'all', label: '全部规则', badge: '全集' },
  { key: 'currency', label: '鸡/羊/牛/馒头货币体系', badge: '牧场单位' },
  { key: 'main_mode', label: '维度1 · 主盘玩法', badge: '主盘' },
  { key: 'side_pot', label: '维度2 · 同局叠加副盘', badge: '把挂/牛牛/金花' },
  { key: 'variant', label: '维度3 · 选人与对局变体', badge: '趣味变体' },
  { key: 'metric', label: '维度4 · 计分与公平补偿', badge: '综合分/OP分' },
  { key: 'bounty_discipline', label: '维度5 · 赏金/翻倍/禁炸', badge: '五杀/三禁' },
  { key: 'void_audit', label: '维度6 · 流局与异常局', badge: '流局/结算' },
];

export const RULES_ENCYCLOPEDIA: RuleDocItem[] = [
  // ================= CURRENCY =================
  {
    id: 'cur_ranch_streamer',
    dimension: 'currency',
    dimensionLabel: '牧场单位体系',
    title: '鸡 / 羊 / 牛 / 馒头 代指体系（主播大桌实证口径）',
    aliases: ['牧场单位', '1鸡100', '1羊1000', '1牛10000', '馒头筹码'],
    playerCount: '不限',
    summary:
      '直播与海克斯大乱斗圈内用牲畜代指积分/注额的经典“牧场黑话”，记账时按十进制进位拆分。',
    details: [
      '主播大桌（炫神 / 龙神牧场海斗桌连续账本实证）：1只鸡 🐔 = 100，1只羊 🐑 = 1,000，1头牛 🐂 = 10,000。',
      '“馒头”常指最小基础筹码/基础注单位（或余数零头）。',
      '例：单日净输 -1,300 记作「-1羊 3鸡」；净赢 +12,500 记作「+1牛 2羊 5鸡」。',
      '亲友娱乐桌无强制统一比例，常见缩放档位：迷你档 (1/10/100)、亲友十进制 (10/100/1000)、亲友 1:5:10 (10/50/100)，本系统支持全自定义换算基数与一键双视图切换。',
    ],
    example: '炫神牧场账本示例：净盈亏 -1,300 → 牧场视图显示「-1🐑羊 3🐔鸡」。',
    tags: ['鸡羊牛', '馒头', '牧场黑话', '实证'],
  },

  // ================= DIMENSION 1: MAIN MODES =================
  {
    id: 'main_grab1',
    dimension: 'main_mode',
    dimensionLabel: '维度1 · 主盘玩法',
    title: '41 / 4抓1 / 抓1（末位发包）',
    aliases: ['41局', '4抓1', '抓1', '3抓1', '垫底发包'],
    playerCount: '3~5人',
    summary:
      '最经典的 ARAM 红包局主盘：赛后排名倒数第 1 名向其余 N-1 名队友发包。',
    details: [
      '固定每人1份：倒数第 1 向其余每人各付 1 份基础注（5人局即出 4 份，每人收 1 份）。',
      '单包平分：倒数第 1 发 1 个总包，其余 N-1 人均分（精确到分，余数按名次顺延 1 分保证零和）。',
      '虚拟拼手气拆包：倒数第 1 发 1 个总包，系统按微信红包“二倍均值法”现场随机拆分到分写入账本，保留手气王刺激感又不用局局真转账。',
      '垫底并列处理：支持“平局作废”或“并列垫底者平摊发包”。',
    ],
    example: '5人4抓1，基础注 1鸡(100)：第5名共出 4鸡(400)，第1~4名各收 1鸡(100)。',
    tags: ['主盘', '4抓1', '拼手气'],
    quickApply: {
      label: '套用 4抓1 玩法',
      patch: { mode: 'grab_1', grab1PayoutStyle: 'per_winner' },
    },
  },
  {
    id: 'main_grab2',
    dimension: 'main_mode',
    dimensionLabel: '维度1 · 主盘玩法',
    title: '2抓2 / 保三 / 3抓2 / 阶梯排位',
    aliases: ['保三', '2抓2', '后二发包', '全梯度排位'],
    playerCount: '4~5人',
    summary:
      '减少“只抓一个人”的极端波动：5人局第3名保本，前2赢、后2发；4人局后2给前2发。',
    details: [
      '5人保三对位：第5→第1、第4→第2，第3名不赢不输（保三）。',
      '4人2抓2：第4→第1、第3→第2，无人轮空。',
      '奖池合发变体：后2名各出1份合入奖池，前2名平分或虚拟拼手气拆包。',
      '保三加重变体：第5名出双份(2×)给第1名，第4名出单份(1×)给第2名。',
      '全梯度排位：5人按 +2 / +1 / 0 / -1 / -2（4人 +2 / +1 / -1 / -2）全员按名次结算，每一名都重要。',
    ],
    example: '5人保三加重，基础注 1鸡：第5出2鸡→第1，第4出1鸡→第2，第3保本0。',
    tags: ['主盘', '保三', '2抓2', '阶梯排位'],
    quickApply: {
      label: '套用 5人保三对位',
      patch: { mode: 'grab_2', grab2Variant: 'keep3_paired' },
    },
  },
  {
    id: 'main_212',
    dimension: 'main_mode',
    dimensionLabel: '维度1 · 主盘玩法',
    title: '212 楼层分组 / 随机 2+2+1 / 4人 2v2',
    aliases: ['212', '楼层局', '3F单人双倍', '随机221', '2v2'],
    playerCount: '4~5人',
    summary:
      '主播高人气团队博弈：A队(1+2F)、B队(3F单人×2补偿)、C队(4+5F)，最低队付最高队、中间队保本。',
    details: [
      '分组方式：按选人界面楼层固定 A(1+2F)/B(3F单人)/C(4+5F)，也可赛前随机抽签 2+2+1；4人局为 2v2 两队对决。',
      '3F 单人计分补偿：B队仅有 3F 一人，其计分自动 ×2 与双人队总和对抗（经典综合分即 伤害×2 + 承伤）。',
      '筹码与双倍风险收益：每队总筹码相等（teamTransfer）；双人队每人各出/收 0.5 份，3F 单人输或赢独自承担/独享整份（双人队员的 2 倍！）。',
      '平局规则：最高队或最低队出现并列平局时默认主盘作废不结算（可切换平分）。',
    ],
    example:
      '每队总筹码 2鸡(200)：若 A队最高、B队(3F)最低，则 3F 单人独付 2鸡，A队 1F/2F 各收 1鸡，C队保本。',
    tags: ['主盘', '212', '3F×2', '团队博弈'],
    quickApply: {
      label: '套用 212 楼层模式',
      patch: { mode: 'mode_212', metricType: 'classic_composite' },
    },
  },
  {
    id: 'main_10p',
    dimension: 'main_mode',
    dimensionLabel: '维度1 · 主盘玩法',
    title: '10人自定义内战 & 护送王子（4保1比王子输出）',
    aliases: ['10人内战', '5v5内战', '护送王子', '双边212'],
    playerCount: '10人（6~10人）',
    summary:
      '大车队 5v5 自定义房间专属：支持胜负局、总分局、双边212，以及极富节目效果的“护送王子”。',
    details: [
      '5v5 胜负/伤害内战：红蓝两队比胜负或团队总伤害/总综合分，败方全队给胜方全队发包。',
      '护送王子（4保1）：开局红蓝双方各指定 1 名“王子”，其余 4 人当侍卫全力保王子或集火敌方王子；赛后只比双方王子的伤害决定全队 5 人输赢！（可选王子双倍赏罚）',
      '双边 2+2+1：红蓝两队内部各自独立跑一套 212 规则，一次录入 10 人数据自动双边出账。',
    ],
    example: '护送王子：蓝方王子打 52,000、红方王子打 48,000 → 蓝方全队获胜，红方5人给蓝方5人发包。',
    tags: ['主盘', '10人内战', '护送王子'],
    quickApply: {
      label: '套用 10人护送王子',
      patch: { mode: 'custom_10p', custom10pVariant: 'escort_prince', variantTag: '护送王子' },
    },
  },
  {
    id: 'main_vote',
    dimension: 'main_mode',
    dimensionLabel: '维度1 · 主盘玩法',
    title: '暗投战犯 / 抓卧底局',
    aliases: ['投战犯', '抓内鬼', '狼人杀大乱斗'],
    playerCount: '4~5人',
    summary: '不唯数据论！赛后全员匿名投票选出最坑战犯发包，或提前暗抽 1 名“卧底”演戏。',
    details: [
      '暗投战犯：赛后每人投 1 票，得票最高者发包（平票可由平票者共担）。',
      '抓卧底局：赛前抽 1 名卧底（目标在不被发现的前提下输掉游戏或达成暗指标）；若赛后被投票抓出则卧底赔全队，若成功逃脱则全队赔卧底！',
    ],
    tags: ['主盘', '投票', '卧底'],
    quickApply: {
      label: '套用 暗投战犯模式',
      patch: { mode: 'vote_culprit' },
    },
  },

  // ================= DIMENSION 2: SIDE POTS =================
  {
    id: 'side_hooks',
    dimension: 'side_pot',
    dimensionLabel: '维度2 · 叠加副盘',
    title: '把挂（持续宿敌对赌）vs 单挂 / 临挂 / 1v4 围剿',
    aliases: ['把挂', '单挂', '临挂', '挂包', '1v4', '随机Solo'],
    playerCount: '2~5人',
    summary: '同局可无限叠加的私人恩怨副盘：把挂跨局自动结算并累计大比分（如 18-28），直至解挂。',
    details: [
      '把挂（Persistent Hook）：两位玩家约定每局比伤害/综合分，输家每局额外付 1 份挂包。系统自动带入每局、累计总比分与净盈亏。',
      '关键实证规则：即使某局主盘因平局或特殊原因流局作废（仅作废主盘），把挂依然可以独立照常结算！',
      '单挂 / 临挂：仅本局临时起意的 1v1 加注（如选到招牌英雄临时喊“谁敢挂我”）。',
      '一人挂四家 (1v4) / 4v1 围剿：自信哥单挑其余四人，逐一结算，赢了通吃四家、输了赔四家。',
    ],
    example: 'A 与 B 绑定 1鸡/局 把挂，连打 10 局比分 6-4，A 净赢 B 2鸡；中间第 4 局主盘作废，把挂照常计入。',
    tags: ['把挂', '临挂', '1v4', '副盘'],
  },
  {
    id: 'side_niuniu',
    dimension: 'side_pot',
    dimensionLabel: '维度2 · 叠加副盘',
    title: '伤害数字算牛牛（5位数斗牛）',
    aliases: ['伤害牛牛', '斗牛', '五小加炸', '神龙炸弹', '21111'],
    playerCount: '2~10人',
    summary: '极受欢迎的纯运气副盘！用赛后伤害数字的 5 个数字凑牛牛，支持 6/7 位数自动枚举最优 5 位。',
    details: [
      '取数规则：5位数直接取；6/7位数支持“自由选最优5位”（自动枚举 C(n,5) 全部组合选最强牌型）或固定取末5位/前5位；4位数可选“高位补0”或“直接判没牛”。',
      '“0”的语义开关：扑克口径 (0 = 10，算牛当10点，但不满足五小牛≤4，67890可成顺子) vs 纯数字口径 (0 = 0，可触发五小牛，01234成顺子)。',
      '完整牌型梯度：没牛 < 牛一~牛九 < 牛牛 < 顺子牛 < 葫芦牛(AAABB) < 炸弹牛(AAAAB) < 五小牛(5位全≤4且和≤10) < 五小加炸/神龙炸弹(如 21111，倍率叠加默认15×) < 豹子/五条(AAAAA)。',
      '平局裁定开关：比最大单数字 / 比总伤害 / 和局。',
      '赔付拓扑开关：两两通比 C(N,2) / 庄闲制 / 最大通吃。',
    ],
    example: '伤害 21,111：同时满足 4个1(炸弹牛) + 全≤4且和=6≤10(五小牛) → 触发「五小加炸(神龙炸弹) 15×」！',
    tags: ['牛牛', '副盘', '神龙炸弹', 'C(n,5)'],
    quickApply: {
      label: '开启 伤害牛牛副盘',
      patch: { enableNiuniu: true },
    },
  },
  {
    id: 'side_jinhua',
    dimension: 'side_pot',
    dimensionLabel: '维度2 · 叠加副盘',
    title: '伤害尾数炸金花（末3位比牌）',
    aliases: ['尾数炸金花', '伤害炸金花', '末三位'],
    playerCount: '2~10人',
    summary: '取赛后伤害的最后 3 位数字比大小：豹子 (AAA) > 顺子 > 对子 (AAB) > 散牌。',
    details: [
      '与伤害牛牛一样完全不看战绩高低，纯看尾数玄学，哪怕辅助打出 12,888 也能凭豹子 888 横扫全场。',
      '支持两两通比 / 最大通吃 / 最小发包三种赔付方式，倍率可自定义（默认散牌1×、对子2×、顺子3×、豹子5×）。',
    ],
    tags: ['炸金花', '尾数', '副盘'],
    quickApply: {
      label: '开启 尾数炸金花副盘',
      patch: { enableJinhua: true },
    },
  },
  {
    id: 'side_diff_and_bet',
    dimension: 'side_pot',
    dimensionLabel: '维度2 · 叠加副盘',
    title: '伤害差额计费 & 外围买马（观战参与）',
    aliases: ['伤害差额', '每千伤计费', '外围', '买马', '观战下注'],
    playerCount: '不限（含观战）',
    summary: '按伤害分差阶梯计费（支持单局封顶防破产），并允许候补/观战朋友开盘买马。',
    details: [
      '伤害差额计费：如“每差 1,000 伤害 = 1 单位”，可选“末位赔首位”或“两两按差额结”，强推开启单局封顶。',
      '外围 / 买马：观战席成员可加入房间角色为「观战」，参与每局外围对赌，局末统一并入总账单最小转账结算！',
    ],
    tags: ['伤害差额', '外围', '买马', '观战'],
    quickApply: {
      label: '开启 伤害差额计费',
      patch: { enableDamageDiff: true },
    },
  },

  // ================= DIMENSION 3: VARIANTS =================
  {
    id: 'var_pick_rules',
    dimension: 'variant',
    dimensionLabel: '维度3 · 选人与对局变体',
    title: '十大热门选人与对局变体（马喽局 / 一条命 / 叠钢 / 不拿头）',
    aliases: ['马喽局', '一条命', '叠钢局', '打铁局', '不拿头局', '发包王轮盘'],
    playerCount: '4~5人',
    summary: '叠加在任意主盘上的趣味限制规则，记账时通过“变体标签”一键打标留档。',
    details: [
      '严苛随机禁换局：禁止摇骰子、禁止与队友换英雄，随机到什么玩什么。',
      '马喽局（给下家选英雄）：按 1F→2F→3F→4F→5F→1F 环状顺位给下家从备战席挑英雄（通常专挑难打伤害的）。',
      '一条命红包局：禁骰子、限定出门装，阵亡一次立刻泉水挂机不许出泉水，最后比存活期间伤害！',
      '明牌伤害局：对局中途每隔几分钟必须公屏报自己当前伤害，制造心理压迫。',
      '叠钢局 / 纯锻体打铁局：全员必出心之钢比层数，或全员只买锻体/帽子比数量。',
      '只刷伤害不拿头局：只许消耗不许 K 头，每拿 1 个人头扣除固定伤害分（如 -3,000 伤害/头）或直接罚款！',
      '治疗量比拼局 / 镜像出装局：全员同出装路线，或比治疗量。',
      '发包王轮盘局：每局垫底发包的“发包王”获得特权，指定下一局采用什么玩法变体！',
    ],
    tags: ['马喽局', '一条命', '叠钢', '不拿头', '轮盘局'],
    quickApply: {
      label: '套用 只刷伤害不拿头局(-3000/头)',
      patch: {
        metricType: 'damage',
        killPenaltyPerKill: 3000,
        variantTag: '只刷伤害不拿头',
      },
    },
  },

  // ================= DIMENSION 4: METRICS =================
  {
    id: 'met_formulas',
    dimension: 'metric',
    dimensionLabel: '维度4 · 计分与公平补偿',
    title: '经典综合分 / 简化版 OP 综合评分 / 个人让分系数',
    aliases: ['综合分', 'OP分', '让分补偿', '坦克平衡'],
    playerCount: '不限',
    summary: '解决纯看伤害时坦克/软辅天然吃亏的问题，兼顾数据客观与开黑平衡。',
    details: [
      '纯对英雄伤害：最直观无争议，适合快节奏娱乐。',
      '经典综合分：伤害 + 承伤 ÷ 2；在 212 模式中 3F 单人自动乘 2，即 伤害×2 + 承伤。',
      '简化版 OP 综合分 (0~10分)：4×(伤/均伤) + 2×(承/均承) + 2×(经/均经) + (K×1.0 + A×0.7 - D×0.8)/10，截断至 [0, 10]。',
      '个人让分/系数投票补偿：选到纯辅助/弱势近战时，全队投票给予系数补偿（1.00× ~ 5.00×）或固定让伤（如 +8,000 伤害）。',
      '趣味单项指标：治疗量、心之钢层数、承伤榜、送头榜（死亡最多发包）、经济最低、锻体帽子数。',
    ],
    tags: ['综合分', 'OP分', '让分系数', '平衡公式'],
    quickApply: {
      label: '切换为 简化版 OP 综合分',
      patch: { metricType: 'op_score' },
    },
  },

  // ================= DIMENSION 5: BOUNTIES & DISCIPLINE =================
  {
    id: 'bounty_penta_crit',
    dimension: 'bounty_discipline',
    dimensionLabel: '维度5 · 赏金与翻倍',
    title: '五杀赏金 / 胜负联动倍率 / 伤害断层暴击翻倍',
    aliases: ['五杀赏金', '输局翻倍', '输局加抓', '伤害断层', '不足一半翻倍'],
    playerCount: '不限',
    summary: '高光时刻与极端拉胯的赏罚杠杆，大幅提升每局情绪价值。',
    details: [
      '五杀赏金：每拿 1 次五杀，其余队友每人付 1 份赏金（单局多五杀可叠加）；可选“五杀免本局垫底”、“本局主盘注额×2”以及“抢五杀罚款”。',
      '胜负联动倍率：赢局 1×，输局主盘自动 2×（或开启“输局加抓1人”，4抓1自动升级为后2发包）。',
      '伤害断层暴击翻倍：垫底者伤害低于固定红线（如 < 10,000）或不足第 1 名的一半（< 50%）时，主盘注额自动翻倍！',
      '其他快捷事件：一血赏金、四杀赏金、超神赏金、0死铁人赏金。',
    ],
    tags: ['五杀', '翻倍', '断层暴击', '胜负联动'],
  },
  {
    id: 'bounty_banned_augments',
    dimension: 'bounty_discipline',
    dimensionLabel: '维度5 · 禁炸与纪律罚款',
    title: '海克斯“禁炸局”精确三禁海克斯 & 纪律罚款',
    aliases: ['禁炸局', '俯冲轰炸', '小丑学院', '鲨鱼诱饵', '点水晶罚款'],
    playerCount: '不限',
    summary: '海克斯大乱斗核心防刷伤条款：严禁选取 3 个死亡自爆/召唤类超模海克斯。',
    details: [
      '① 俯冲轰炸（ARAM_DiveBomber，ID 1025，银色）—— 阵亡自爆高额真伤。',
      '② 小丑学院（ARAM_ClownCollege，ID 1310，棱彩）—— 隐身+死亡自爆。',
      '③ 鲨鱼诱饵（FishBait，ID 2032，金色）—— 阵亡召唤鲨鱼大范围高伤。',
      '违约处罚三选一：直接勾选该玩家「违约强制垫底」、追加「禁炸违约罚款给队友」、或将本局「流局作废」。',
      '其他常见纪律罚款：选 Ban 英雄、故意偷点水晶不让刷伤、恶意早投、禁骰局偷买骰子。',
    ],
    tags: ['禁炸局', '俯冲轰炸', '小丑学院', '鲨鱼诱饵', '罚款'],
    quickApply: {
      label: '标记 禁炸局 标签',
      patch: { variantTag: '禁炸局' },
    },
  },

  // ================= DIMENSION 6: VOID & AUDIT =================
  {
    id: 'void_settlement',
    dimension: 'void_audit',
    dimensionLabel: '维度6 · 流局与局末结算',
    title: '流局作废 / 中途下桌结清 / 局末最优最小转账',
    aliases: ['流局', '怨恨锁链', '中途下桌', '最小转账', '状态压缩DP'],
    playerCount: '不限',
    summary: '让一整晚的账本零误差、零扯皮：异常局可精准作废，中途走人可单独结清，散场一键最少次转账。',
    details: [
      '两级流局作废：遇到怨恨锁链、狙击/掉线、违约重随或平局时，支持「整局流局作废(全流水归0)」或「仅主盘作废(把挂与副盘照常结算)」，均保留完整战绩备注可供复盘。',
      '规则快照（Rule Snapshot）：每局独立固化当时的规则配置，后续修改房间默认规则绝不篡改历史局流水。',
      '中途下桌结清：有朋友提前下机时，一键生成结清转账把其待结余额归 0，不破坏历史总战绩排行，散场时不再牵扯已离场玩家。',
      '全局最优最小转账（Bitmask DP）：≤14 位非零余额玩家采用状态压缩动态规划求最大零和子集数 k，输出数学证明全局最少的 M - k 笔转账；>14 人采用精准 1-to-1 抵消 + 贪心化简。',
    ],
    tags: ['流局', '中途下桌', 'Bitmask DP', '零和守恒'],
  },
];

export function createDefaultRules(baseUnitCents: number = 100 * AMOUNT_SCALE): Omit<RuleSnapshot, 'unitPresetSnapshot'> {
  return {
    main: {
      mode: 'grab_1',
      baseStakeCents: baseUnitCents, // 1 chicken in streamer preset (100)
      grab1PayoutStyle: 'per_winner',
      grab1TiePolicy: 'void',
      grab2Variant: 'keep3_paired',
      ladderWeights: [2, 1, 0, -1, -2],
      mode212VoidOnTie: true,
      custom10pVariant: 'team_5v5_win',
      custom10pWinnerSide: 'blue',
      princeDoubleStake: false,
      voteUndercoverMode: false,
      undercoverCaught: true,
    },
    metric: {
      metricType: 'damage',
      rankDirection: 'higher_wins',
      applyHandicap: true,
      killPenaltyPerKill: 0,
    },
    winLoss: {
      enabled: false,
      lossMultiplier: 2,
      lossExtraGrab: false,
    },
    damageGapCrit: {
      enabled: false,
      minDamageThreshold: 10000,
      halfOfFirstEnabled: true,
      ratioThreshold: 0.5,
      multiplier: 2,
    },
    pentakill: {
      bountyPerTeammateCents: baseUnitCents,
      exemptFromBottom: false,
      doubleMainStake: false,
    },
    niuniu: {
      enabled: false,
      baseStakeCents: Math.max(1, Math.round(baseUnitCents / 2)),
      digitMode: 'best_5',
      shortDigitPolicy: 'pad_zero',
      zeroMode: 'poker_ten',
      tieBreaker: 'max_digit',
      topology: 'round_robin',
      multipliers: {
        no_niu: 1,
        niu_1: 1,
        niu_2: 1,
        niu_3: 1,
        niu_4: 1,
        niu_5: 1,
        niu_6: 1,
        niu_7: 2,
        niu_8: 2,
        niu_9: 3,
        niu_niu: 4,
        straight_niu: 5,
        full_house_niu: 6,
        bomb_niu: 7,
        five_small_niu: 8,
        five_small_bomb: 15,
        five_of_a_kind: 20,
      },
    },
    jinhua: {
      enabled: false,
      baseStakeCents: Math.max(1, Math.round(baseUnitCents / 2)),
      zeroMode: 'poker_ten',
      topology: 'round_robin',
      multipliers: {
        high_card: 1,
        pair: 2,
        straight: 3,
        leopard: 5,
      },
    },
    damageDiff: {
      enabled: false,
      stepDamage: 1000,
      ratePerStepCents: Math.max(1, Math.round(baseUnitCents / 10)),
      capCents: baseUnitCents * 5,
      mode: 'last_vs_first',
    },
  };
}

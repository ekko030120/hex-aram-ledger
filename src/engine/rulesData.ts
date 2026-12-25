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
  { key: 'currency', label: '鸡/羊/牛/馒头牧场积分体系', badge: '牧场单位' },
  { key: 'main_mode', label: '维度1 · 主玩法', badge: '主玩法' },
  { key: 'side_pot', label: '维度2 · 同局叠加互动玩法', badge: '把挂/凑十/尾数' },
  { key: 'variant', label: '维度3 · 选人与对局变体', badge: '趣味变体' },
  { key: 'metric', label: '维度4 · 计分与公平补偿', badge: '综合分/OP分' },
  { key: 'bounty_discipline', label: '维度5 · 高光加分/翻倍/禁炸', badge: '五杀/三禁' },
  { key: 'void_audit', label: '维度6 · 流局与清分归档', badge: '流局/清分' },
];

export const RULES_ENCYCLOPEDIA: RuleDocItem[] = [
  // ================= CURRENCY =================
  {
    id: 'cur_ranch_streamer',
    dimension: 'currency',
    dimensionLabel: '牧场积分体系',
    title: '鸡 / 羊 / 牛 / 馒头 牧场积分体系（十进制换算口径）',
    aliases: ['牧场单位', '1鸡100', '1羊1000', '1牛10000', '馒头积分'],
    playerCount: '不限',
    summary:
      '海克斯大乱斗开黑圈常用的趣味牧场计数单位，统计积分时按十进制进位拆分。',
    details: [
      '大比分档：1只鸡 🐔 = 100，1只羊 🐑 = 1,000，1头牛 🐂 = 10,000。',
      '“馒头”指最小基础积分单位（或不足 1 鸡的余数零头）。',
      '例：累计净分 -1,300 显示为「-1羊 3鸡」；累计净分 +12,500 显示为「+1牛 2羊 5鸡」。',
      '亲友局可自由选择比例档位：迷你档 (1/10/100)、亲友十进制 (10/100/1000)、亲友 1:5:10 (10/50/100)，系统支持全自定义换算基数与一键双视图切换。',
    ],
    example: '牧场算分示例：净积分 -1,300 → 牧场视图显示「-1🐑羊 3🐔鸡」。',
    tags: ['鸡羊牛', '馒头', '牧场积分', '换算'],
  },

  // ================= DIMENSION 1: MAIN MODES =================
  {
    id: 'main_grab1',
    dimension: 'main_mode',
    dimensionLabel: '维度1 · 主玩法',
    title: '41 / 4抓1 / 抓1（末位让分）',
    aliases: ['41局', '4抓1', '抓1', '3抓1', '垫底让分'],
    playerCount: '3~5人',
    summary:
      '最经典的 ARAM 伤害局主玩法：赛后排名倒数第 1 名向其余 N-1 名队友记分。',
    details: [
      '固定每人1份：倒数第 1 向其余每人各记 1 份基准分（5人局即出 4 份，每人加 1 份）。',
      '均分池：倒数第 1 记出 1 份总池，其余 N-1 人均分（整数精确拆分，余数按名次顺延保证严格零和）。',
      '趣味随机分池：倒数第 1 记出总分池，系统按“二倍均值法”现场随机拆分写入总分榜，兼顾趣味波动与零误差。',
      '垫底并列处理：支持“平局作废”或“并列垫底者平摊让分”。',
    ],
    example: '5人4抓1，基准分 1鸡(100)：第5名共记出 4鸡(400)，第1~4名各加 1鸡(100)。',
    tags: ['主玩法', '4抓1', '随机分池'],
    quickApply: {
      label: '套用 4抓1 玩法',
      patch: { mode: 'grab_1', grab1PayoutStyle: 'per_winner' },
    },
  },
  {
    id: 'main_grab2',
    dimension: 'main_mode',
    dimensionLabel: '维度1 · 主玩法',
    title: '2抓2 / 保三 / 1收2跑3出 / 首位独收 / 阶梯排位',
    aliases: ['保三', '2抓2', '1收2跑3出', '首尾对决', '首位独收', '三人场23给1', '全梯度排位'],
    playerCount: '3~5人',
    summary:
      '支持多种灵活排位口径：5人保三、4人2抓2、全人数首尾对决（3人即1收2跑3出）、首位独收（3人即2、3给1）与全梯度排位。',
    details: [
      '1收2跑3出 / 首尾对决：末位向第1名记1份，中间名次全部持平（3人局即第1收、第2持平、第3出）。',
      '首位独收（三人场 2、3→1）：除第1名外其余每人各向第1名记1份（3人局即第2、3名各给第1名1份）。',
      '5人保三对位：第5→第1、第4→第2，第3名持平（保三）；4人2抓2：第4→第1、第3→第2。',
      '合池分摊变体：后2名各出1份合入分池，前2名均分或随机分池。',
      '保三加重变体：第5名出双份(2×)给第1名，第4名出单份(1×)给第2名。',
      '全梯度排位：5人按 +2 / +1 / 0 / -1 / -2（4人 +2 / +1 / -1 / -2）全员按名次计分，每一名都重要。',
    ],
    example: '3人局基准分 1鸡：选「1收2跑3出」为 +1 / 0 / -1；选「首位独收」为 +2 / -1 / -1（2、3给1）。',
    tags: ['主玩法', '保三', '1收2跑3出', '首位独收', '2抓2', '阶梯排位'],
    quickApply: {
      label: '套用 5人保三对位',
      patch: { mode: 'grab_2', grab2Variant: 'keep3_paired' },
    },
  },
  {
    id: 'main_212',
    dimension: 'main_mode',
    dimensionLabel: '维度1 · 主玩法',
    title: '212 楼层分组 / 随机 2+2+1 / 4人 2v2',
    aliases: ['212', '楼层局', '3F单人双倍', '随机221', '2v2'],
    playerCount: '4~5人',
    summary:
      '高人气团队分队玩法：A队(1+2F)、B队(3F单人×2补偿)、C队(4+5F)，最低队向最高队记分、中间队持平。',
    details: [
      '分组方式：按选人界面楼层固定 A(1+2F)/B(3F单人)/C(4+5F)，也可赛前随机抽签 2+2+1；4人局为 2v2 两队对决。',
      '3F 单人计分补偿：B队仅有 3F 一人，其计分自动 ×2 与双人队总和对抗（经典综合分即 伤害×2 + 承伤）。',
      '分值与双倍权责：每队基准总分相等；双人队每人各承担/获得 0.5 份，3F 单人独自承担或独享整份（双人队员的 2 倍）。',
      '平局规则：最高队或最低队出现并列平局时默认主局作废不计分（可切换平分）。',
    ],
    example:
      '每队基准分 2鸡(200)：若 A队最高、B队(3F)最低，则 3F 单人记出 2鸡，A队 1F/2F 各加 1鸡，C队持平。',
    tags: ['主玩法', '212', '3F×2', '团队分队'],
    quickApply: {
      label: '套用 212 楼层模式',
      patch: { mode: 'mode_212', metricType: 'classic_composite' },
    },
  },
  {
    id: 'main_10p',
    dimension: 'main_mode',
    dimensionLabel: '维度1 · 主玩法',
    title: '10人自定义内战 & 护送王子（4保1比王子输出）',
    aliases: ['10人内战', '5v5内战', '护送王子', '双边212'],
    playerCount: '10人（6~10人）',
    summary:
      '大车队 5v5 自定义房间专属：支持胜负局、总分局、双边212，以及极富节目效果的“护送王子”。',
    details: [
      '5v5 胜负/伤害内战：红蓝两队比胜负或团队总伤害/总综合分，败方全队向胜方全队记分。',
      '护送王子（4保1）：开局红蓝双方各指定 1 名“王子”，其余 4 人当侍卫全力保王子或集火敌方王子；赛后只比双方王子的伤害决定全队 5 人胜负！（可选王子双倍积分）',
      '双边 2+2+1：红蓝两队内部各自独立跑一套 212 规则，一次录入 10 人数据自动双边算分。',
    ],
    example: '护送王子：蓝方王子打 52,000、红方王子打 48,000 → 蓝方全队获胜，红方5人向蓝方5人记分。',
    tags: ['主玩法', '10人内战', '护送王子'],
    quickApply: {
      label: '套用 10人护送王子',
      patch: { mode: 'custom_10p', custom10pVariant: 'escort_prince', variantTag: '护送王子' },
    },
  },
  {
    id: 'main_vote',
    dimension: 'main_mode',
    dimensionLabel: '维度1 · 主玩法',
    title: '暗投战犯 / 抓卧底局',
    aliases: ['投战犯', '抓内鬼', '狼人杀大乱斗'],
    playerCount: '4~5人',
    summary: '不唯数据论！赛后全员匿名投票选出本局战犯记分，或提前暗抽 1 名“卧底”演戏。',
    details: [
      '暗投战犯：赛后每人投 1 票，得票最高者让分（平票可由平票者共担）。',
      '抓卧底局：赛前抽 1 名卧底（目标在不被发现的前提下输掉游戏或达成暗指标）；若赛后被投票抓出则卧底向全队记分，若成功逃脱则全队向卧底加分！',
    ],
    tags: ['主玩法', '投票', '卧底'],
    quickApply: {
      label: '套用 暗投战犯模式',
      patch: { mode: 'vote_culprit' },
    },
  },

  // ================= DIMENSION 2: SIDE POTS =================
  {
    id: 'side_hooks',
    dimension: 'side_pot',
    dimensionLabel: '维度2 · 互动玩法',
    title: '把挂（持续宿敌单挑）vs 单局单挑 / 临挂 / 1v4 围剿',
    aliases: ['把挂', '单挂', '临挂', '单挑', '1v4', '随机Solo'],
    playerCount: '2~5人',
    summary: '同局可自由叠加的 1v1 宿敌对决：把挂跨局自动算分并累计大比分（如 18-28），直至解挂。',
    details: [
      '把挂（Persistent Hook）：两位玩家约定每局比伤害/综合分，负方每局额外向胜方记 1 份单挑分。系统自动带入每局、累计总比分与净积分。',
      '独立结算规则：即使某局主局因平局或特殊原因流局作废（仅作废主局），把挂依然可以独立照常结算！',
      '单挂 / 临挂：仅本局临时发起的 1v1 单挑（如选到招牌英雄临时喊“谁来单挑”），支持自定义伤害比与系数比。',
      '一人挂四家 (1v4) / 4v1 围剿：单人同时挑战其余四人，逐一结算对比伤害。',
    ],
    example: 'A 与 B 绑定 1鸡/局 把挂，连打 10 局比分 6-4，A 净得 2鸡；中间第 4 局主局作废，把挂照常计入。',
    tags: ['把挂', '临挂', '1v4', '单挑'],
  },
  {
    id: 'side_niuniu',
    dimension: 'side_pot',
    dimensionLabel: '维度2 · 互动玩法',
    title: '5位数伤害凑十趣味赛（数字组合算分）',
    aliases: ['伤害凑十', '数字凑十', '五小四同', '21111满贯', '21111'],
    playerCount: '2~10人',
    summary: '极受欢迎的纯趣味数字玩法！用赛后伤害数字的 5 位数字凑 10 的倍数，支持 6/7 位数自动枚举最优 5 位。',
    details: [
      '取数规则：5位数直接取；6/7位数支持“自由选最优5位”（自动枚举 C(n,5) 全部组合选最强组合）或固定取末5位/前5位；4位数可选“高位补0”或“直接判无凑十”。',
      '“0”的语义开关：0=10 进位口径（0 当 10 计，不满足五小数≤4，67890 可成五连顺）vs 0=0 纯数字口径（0 当 0 计，可触发五小数，01234 成五连顺）。',
      '完整组合梯度：无凑十 < 凑十·1点~9点 < 满十 < 五连顺 < 三带二(AAABB) < 四连同(AAAAB) < 五小数(5位全≤4且和≤10) < 五小四同/21111满贯(默认15×) < 五连同(AAAAA)。',
      '平局裁定开关：比最大单数字 / 比总伤害 / 和局。',
      '对比方式开关：全员两两对比 C(N,2) / 擂主挑战制 / 榜首独揽。',
    ],
    example: '伤害 21,111：同时满足 4个1(四连同) + 全≤4且和=6≤10(五小数) → 触发「五小四同(21111满贯) 15×」！',
    tags: ['伤害凑十', '互动玩法', '21111', 'C(n,5)'],
    quickApply: {
      label: '开启 伤害凑十玩法',
      patch: { enableNiuniu: true },
    },
  },
  {
    id: 'side_jinhua',
    dimension: 'side_pot',
    dimensionLabel: '维度2 · 互动玩法',
    title: '伤害末三位数字比拼（尾数趣味赛）',
    aliases: ['尾数比拼', '伤害末三位', '末三位'],
    playerCount: '2~10人',
    summary: '取赛后伤害的最后 3 位数字比大小：三连同 (AAA) > 三连号 > 双同号 (AAB) > 单数。',
    details: [
      '与伤害凑十一样完全不看伤害高低，纯看尾数趣味组合，哪怕辅助打出 12,888 也能凭三连同 888 逆袭夺冠。',
      '支持两两对比 / 榜首独揽 / 末位让分三种算分方式，系数可自定义（默认单数1×、双同号2×、三连号3×、三连同5×）。',
    ],
    tags: ['末三位', '尾数', '互动玩法'],
    quickApply: {
      label: '开启 末三位数字比拼',
      patch: { enableJinhua: true },
    },
  },
  {
    id: 'side_diff_and_bet',
    dimension: 'side_pot',
    dimensionLabel: '维度2 · 互动玩法',
    title: '伤害差额计分 & 观战互动加分',
    aliases: ['伤害差额', '每千伤计分', '观战互动', '互动加分'],
    playerCount: '不限（含观战）',
    summary: '按伤害分差阶梯计分（支持单局封顶防失衡），并允许候补/观战朋友参与互动加分。',
    details: [
      '伤害差额计分：如“每差 1,000 伤害 = 1 单位”，可选“末位给首位”或“两两按差额算”，推荐开启单局封顶。',
      '观战互动加分：观战席成员可加入房间角色为「观战」，参与每局趣味互动预测加分，散场统一并入总分表最少步数清分！',
    ],
    tags: ['伤害差额', '互动加分', '观战'],
    quickApply: {
      label: '开启 伤害差额计分',
      patch: { enableDamageDiff: true },
    },
  },

  // ================= DIMENSION 3: VARIANTS =================
  {
    id: 'var_pick_rules',
    dimension: 'variant',
    dimensionLabel: '维度3 · 选人与对局变体',
    title: '十大热门选人与对局变体（马喽局 / 一条命 / 叠钢 / 不拿头）',
    aliases: ['马喽局', '一条命', '叠钢局', '打铁局', '不拿头局', '末位轮盘'],
    playerCount: '4~5人',
    summary: '叠加在任意主玩法上的趣味限制规则，算分时通过“变体标签”一键打标留档。',
    details: [
      '严苛随机禁换局：禁止摇骰子、禁止与队友换英雄，随机到什么玩什么。',
      '马喽局（给下家选英雄）：按 1F→2F→3F→4F→5F→1F 环状顺位给下家从备战席挑英雄（通常专挑难打伤害的）。',
      '一条命生存局：禁骰子、限定出门装，阵亡一次立刻泉水待机不许出泉水，最后比存活期间伤害！',
      '明牌伤害局：对局中途每隔几分钟必须公屏报自己当前伤害，制造心理压迫。',
      '叠钢局 / 纯锻体打铁局：全员必出心之钢比层数，或全员只买锻体/帽子比数量。',
      '只刷伤害不拿头局：只许消耗不许 K 头，每拿 1 个人头扣除固定伤害分（如 -3,000 伤害/头）或记互动扣分！',
      '治疗量比拼局 / 镜像出装局：全员同出装路线，或比治疗量。',
      '末位轮盘玩法：每局垫底的队友获得特权，指定下一局采用什么玩法变体！',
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
      '趣味单项指标：治疗量、心之钢层数、承伤榜、生存榜（死亡最多垫底）、经济最低、锻体帽子数。',
    ],
    tags: ['综合分', 'OP分', '让分系数', '平衡公式'],
    quickApply: {
      label: '切换为 简化版 OP 综合分',
      patch: { metricType: 'op_score' },
    },
  },

  // ================= DIMENSION 5: HIGHLIGHTS & DISCIPLINE =================
  {
    id: 'bounty_penta_crit',
    dimension: 'bounty_discipline',
    dimensionLabel: '维度5 · 高光加分与翻倍',
    title: '五杀高光加分 / 胜负联动倍率 / 伤害断层暴击翻倍',
    aliases: ['五杀加分', '输局翻倍', '输局加抓', '伤害断层', '不足一半翻倍'],
    playerCount: '不限',
    summary: '高光时刻与悬殊分差的积分杠杆，大幅提升每局互动乐趣。',
    details: [
      '五杀高光加分：每拿 1 次五杀，其余队友每人向其加 1 份高光分（单局多五杀可叠加）；可选“五杀免本局垫底”、“本局主局×2”以及“抢五杀互动扣分”。',
      '胜负联动倍率：赢局 1×，输局主局自动 2×（或开启“输局加抓1人”，4抓1自动升级为后2让分）。',
      '伤害断层暴击翻倍：垫底者伤害低于固定红线（如 < 10,000）或不足第 1 名的一半（< 50%）时，主局分值自动翻倍！',
      '其他快捷事件：一血加分、四杀加分、超神加分、0死铁人加分。',
    ],
    tags: ['五杀', '翻倍', '断层暴击', '胜负联动'],
  },
  {
    id: 'bounty_banned_augments',
    dimension: 'bounty_discipline',
    dimensionLabel: '维度5 · 禁炸与规则扣分',
    title: '海克斯“禁炸局”精确三禁海克斯 & 规则扣分',
    aliases: ['禁炸局', '俯冲轰炸', '小丑学院', '鲨鱼诱饵', '点水晶扣分'],
    playerCount: '不限',
    summary: '海克斯大乱斗核心防刷伤条款：约定禁选 3 个死亡自爆/召唤类超模海克斯。',
    details: [
      '① 俯冲轰炸（ARAM_DiveBomber，ID 1025，银色）—— 阵亡自爆巨额真伤。',
      '② 小丑学院（ARAM_ClownCollege，ID 1310，棱彩）—— 隐身+死亡自爆。',
      '③ 鲨鱼诱饵（FishBait，ID 2032，金色）—— 阵亡召唤鲨鱼大范围高伤。',
      '违约处理三选一：直接勾选该玩家「违约强制垫底」、追加「禁炸规则扣分给队友」、或将本局「流局作废」。',
      '其他常见互动扣分：选 Ban 英雄、故意偷点水晶不让刷伤、恶意早投、禁骰局偷买骰子。',
    ],
    tags: ['禁炸局', '俯冲轰炸', '小丑学院', '鲨鱼诱饵', '规则扣分'],
    quickApply: {
      label: '标记 禁炸局 标签',
      patch: { variantTag: '禁炸局' },
    },
  },

  // ================= DIMENSION 6: VOID & AUDIT =================
  {
    id: 'void_settlement',
    dimension: 'void_audit',
    dimensionLabel: '维度6 · 流局与局末清分',
    title: '流局作废 / 中途下桌清分 / 局末最少步数清分',
    aliases: ['流局', '怨恨锁链', '中途下桌', '最少步数清分', '状态压缩DP'],
    playerCount: '不限',
    summary: '让一整晚的牧场积分零误差、零扯皮：异常局可精准作废，中途走人可单独清分，散场一键最少步数清分。',
    details: [
      '两级流局作废：遇到怨恨锁链、狙击/掉线、违约重随或平局时，支持「整局流局作废(全流水归0)」或「仅主局作废(把挂与互动玩法照常结算)」，均保留完整战绩备注可供复盘。',
      '规则快照（Rule Snapshot）：每局独立固化当时的规则配置，后续修改房间默认规则绝不影响历史局记录。',
      '中途下桌清分：有朋友提前下机时，一键生成清分记录把其待清积分归 0，不破坏历史总战绩排行，散场时不再牵扯已离场玩家。',
      '全局最少步数清分（Bitmask DP）：≤14 位非零积分玩家采用状态压缩动态规划求最大零和子集数 k，输出数学证明全局最少的 M - k 步清分方案；>14 人采用精准 1-to-1 抵消 + 贪心化简。',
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

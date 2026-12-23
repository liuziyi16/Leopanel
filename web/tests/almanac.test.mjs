import { ALMANAC_GREETINGS, greetingForMarks, marksByDate } from '../src/almanac.ts'
let fail = 0
const eq = (name, got, want) => {
  if (got !== want) { fail++; console.log('FAIL', name, got, '!=', want) } else console.log('ok', name)
}
const mark = (date, name, kind, priority) => ({ date, name, kind, priority })

// 冬至当天（2026-12-22）专属问候
eq('dongzhi greeting', greetingForMarks([mark('2026-12-22', '冬至', 'jieqi', 86)])?.text, '冬至安康，记得吃饺子')
// 元旦（2027-01-01）
eq('new year greeting', greetingForMarks([mark('2027-01-01', '元旦', 'festival', 90)])?.text, '元旦快乐，新年新气象')
// 年末三天：平安夜/圣诞节/跨年夜（2026-12-24/25/31）
eq('pinganye greeting', greetingForMarks([mark('2026-12-24', '平安夜', 'festival', 60)])?.text, '平安夜，愿你平安喜乐')
eq('shengdan greeting', greetingForMarks([mark('2026-12-25', '圣诞节', 'festival', 65)])?.text, '圣诞快乐，温暖相伴')
eq('kuanian greeting', greetingForMarks([mark('2026-12-31', '跨年夜', 'festival', 75)])?.text, '跨年夜，一起迎新年')
// 春节/除夕/中秋农历节日
eq('chunjie greeting', greetingForMarks([mark('2027-02-06', '春节', 'festival', 100)])?.name, '春节')
eq('chuxi greeting', greetingForMarks([mark('2027-02-05', '除夕', 'festival', 99)])?.name, '除夕')
eq('zhongqiu greeting', greetingForMarks([mark('2026-09-25', '中秋节', 'festival', 92)])?.name, '中秋节')
// 同日多标记取 priority 高者（节日压普通节气）
eq('priority wins', greetingForMarks([
  mark('2026-06-19', '芒种', 'jieqi', 50),
  mark('2026-06-19', '端午节', 'festival', 88),
])?.name, '端午节')
// 无文案标记（中元节）不换问候；无标记回落 null（时段问候）
eq('zhongyuan no greeting', greetingForMarks([mark('2026-08-27', '中元节', 'festival', 30)]), null)
eq('ordinary day fallback', greetingForMarks([]), null)
// 文案表完整性：24 节气 + 主要节日都有文案，长度 ≤12 字（顶栏一行）
const jieqi = ['小寒','大寒','立春','雨水','惊蛰','春分','清明','谷雨','立夏','小满','芒种','夏至','小暑','大暑','立秋','处暑','白露','秋分','寒露','霜降','立冬','小雪','大雪','冬至']
eq('all jieqi have copy', jieqi.every((n) => !!ALMANAC_GREETINGS[n]), true)
eq('copy length cap', Object.values(ALMANAC_GREETINGS).every((t) => [...t].length <= 12), true)
// marksByDate 分组 + 同日 priority 降序
const grouped = marksByDate([
  mark('2026-12-22', '冬至', 'jieqi', 86),
  mark('2026-12-22', '小年', 'festival', 60),
  mark('2027-01-01', '元旦', 'festival', 90),
])
eq('group main mark first', grouped.get('2026-12-22')[0].name, '冬至')
eq('group other day', grouped.get('2027-01-01')[0].name, '元旦')
process.exit(fail ? 1 : 0)

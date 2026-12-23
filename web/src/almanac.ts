/**
 * 节气/节日标记（almanac）纯逻辑：日期由后端 /api/almanac 计算——与
 * 重要日期共用同一套节气/农历表，前端不重算历法，只渲染 + 维护问候
 * 语文案。拉取与按年缓存见 almanac-api.ts（本文件无 IO，可直接单测）。
 */
export interface AlmanacMark {
  /** YYYY-MM-DD（公历） */
  date: string
  /** 如 冬至 / 中秋节 */
  name: string
  kind: 'jieqi' | 'festival'
  /** 同一天多标记时高者为主（后端定义） */
  priority: number
}

/**
 * 节气/节日问候语文案表——改文案只改这里。
 * 当天有标记且表中有文案时，顶栏问候语换成它（不再叠加「上午好」）；
 * 表中没有的标记（如中元节）只进日历，不换问候语。
 * 长度控制在 12 字内：顶栏时钟旁/下方一行放得下，移动端不溢出。
 */
export const ALMANAC_GREETINGS: Record<string, string> = {
  // 24 节气
  小寒: '小寒至，添衣保暖',
  大寒: '大寒岁末，静待春归',
  立春: '立春了，万物向新',
  雨水: '雨水润物，春意渐浓',
  惊蛰: '惊蛰春雷，万物生长',
  春分: '春分昼夜平，春光正好',
  清明: '清明时节，慎终追远',
  谷雨: '谷雨生百谷，春将尽',
  立夏: '立夏了，夏日安好',
  小满: '小满小满，恰到好处',
  芒种: '芒种时节，忙而不茫',
  夏至: '夏至日长，消暑纳凉',
  小暑: '小暑至，宜清凉度夏',
  大暑: '大暑炎炎，注意防暑',
  立秋: '立秋了，暑气渐收',
  处暑: '处暑出暑，秋意渐近',
  白露: '白露凝珠，添件薄衫',
  秋分: '秋分昼夜平，秋色正浓',
  寒露: '寒露至，脚下保暖',
  霜降: '霜降了，记得添衣',
  立冬: '立冬了，宜进补暖身',
  小雪: '小雪至，冬意渐深',
  大雪: '大雪纷飞，围炉取暖',
  冬至: '冬至安康，记得吃饺子',
  // 节日
  元旦: '元旦快乐，新年新气象',
  妇女节: '妇女节快乐',
  劳动节: '劳动节快乐，好好休息',
  母亲节: '母亲节快乐',
  儿童节: '儿童节快乐，童心常在',
  父亲节: '父亲节快乐',
  国庆节: '国庆快乐，假期愉快',
  平安夜: '平安夜，愿你平安喜乐',
  圣诞节: '圣诞快乐，温暖相伴',
  跨年夜: '跨年夜，一起迎新年',
  春节: '新春快乐，万事顺遂',
  除夕: '除夕团圆，年夜饭香',
  元宵节: '元宵节快乐，记得吃汤圆',
  龙抬头: '二月二，龙抬头',
  端午节: '端午安康，记得吃粽子',
  七夕: '七夕快乐',
  中秋节: '中秋快乐，月圆人团圆',
  重阳节: '重阳安康，登高望远',
  腊八节: '腊八节，记得喝腊八粥',
  小年: '小年到，年味渐浓',
}

/** 当天标记里挑问候语：priority 最高且有文案者；无则 null（回落时段问候） */
export function greetingForMarks(
  marks: AlmanacMark[],
): { name: string; text: string } | null {
  let best: AlmanacMark | null = null
  for (const m of marks) {
    if (!ALMANAC_GREETINGS[m.name]) continue
    if (!best || m.priority > best.priority) best = m
  }
  return best ? { name: best.name, text: ALMANAC_GREETINGS[best.name] } : null
}

/** marks 按日期分组（同日已按 priority 降序，主标记在 [0]） */
export function marksByDate(marks: AlmanacMark[]): Map<string, AlmanacMark[]> {
  const map = new Map<string, AlmanacMark[]>()
  for (const m of marks) {
    const list = map.get(m.date) ?? []
    list.push(m)
    map.set(m.date, list)
  }
  for (const list of map.values()) list.sort((a, b) => b.priority - a.priority)
  return map
}


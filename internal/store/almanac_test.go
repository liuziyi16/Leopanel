package store

import (
	"encoding/json"
	"testing"
)

func almanacByName(year int) map[string]AlmanacMark {
	out := map[string]AlmanacMark{}
	for _, m := range AlmanacMarks(year) {
		out[m.Name] = m
	}
	return out
}

func TestAlmanacMarks2026(t *testing.T) {
	marks := AlmanacMarks(2026)
	byName := almanacByName(2026)

	// 24 节气全在，且与重要日期 jieqi 同一计算（冬至/清明已核对样本）。
	jieqi := 0
	for _, m := range marks {
		if m.Kind == "jieqi" {
			jieqi++
		}
		if m.Date[:4] != "2026" {
			t.Errorf("mark %s date %s outside 2026", m.Name, m.Date)
		}
	}
	if jieqi != 24 {
		t.Errorf("jieqi count = %d, want 24", jieqi)
	}
	want := map[string]string{
		"冬至":  "2026-12-22",
		"清明":  "2026-04-05",
		"元旦":  "2026-01-01",
		"劳动节": "2026-05-01",
		"国庆节": "2026-10-01",
		"母亲节": "2026-05-10",
		"父亲节": "2026-06-21",
		"春节":  "2026-02-17",
		"除夕":  "2026-02-16",
		"中秋节": "2026-09-25",
		"小年":  "2026-02-10", // 腊月廿三（农历 2025 年，落在 2026 公历年）
		"平安夜": "2026-12-24",
		"圣诞节": "2026-12-25",
		"跨年夜": "2026-12-31",
	}
	for name, date := range want {
		m, ok := byName[name]
		if !ok {
			t.Errorf("missing mark %s", name)
			continue
		}
		if m.Date != date {
			t.Errorf("%s = %s, want %s", name, m.Date, date)
		}
	}
	// 排序：日期升序，同日 priority 降序。
	for i := 1; i < len(marks); i++ {
		a, b := marks[i-1], marks[i]
		if a.Date > b.Date || (a.Date == b.Date && a.Priority < b.Priority) {
			t.Errorf("marks out of order at %d: %+v before %+v", i, a, b)
		}
	}
	// 优先级：春节 > 除夕 > 中秋 > 冬至 > 普通节气。
	if !(byName["春节"].Priority > byName["除夕"].Priority &&
		byName["除夕"].Priority > byName["中秋节"].Priority &&
		byName["中秋节"].Priority > byName["冬至"].Priority &&
		byName["冬至"].Priority > byName["小雪"].Priority) {
		t.Errorf("priority order wrong: 春节%d 除夕%d 中秋%d 冬至%d 小雪%d",
			byName["春节"].Priority, byName["除夕"].Priority, byName["中秋节"].Priority,
			byName["冬至"].Priority, byName["小雪"].Priority)
	}
}

func TestAlmanacMarksCrossYear(t *testing.T) {
	// 农历 2026 年的腊八/小年/除夕落在 2027 公历年，须出现在 2027 标记里，
	// 且 2026 标记里不重复出现 2027 年的春节。
	byName2027 := almanacByName(2027)
	want := map[string]string{
		"元旦":  "2027-01-01",
		"腊八节": "2027-01-15",
		"小年":  "2027-01-30",
		"除夕":  "2027-02-05",
		"春节":  "2027-02-06",
	}
	for name, date := range want {
		if m, ok := byName2027[name]; !ok || m.Date != date {
			t.Errorf("2027 %s = %+v, want %s", name, m, date)
		}
	}
	if m := almanacByName(2026)["春节"]; m.Date != "2026-02-17" {
		t.Errorf("2026 春节 = %s, want 2026-02-17", m.Date)
	}
}

func TestAlmanacMarksNonNilJSON(t *testing.T) {
	// 空结果也必须是 [] 而非 null（前端 null 防御的后端一半）。
	raw, err := json.Marshal(AlmanacMarks(2026))
	if err != nil || len(raw) == 0 || raw[0] != '[' {
		t.Errorf("marks JSON = %s, err=%v", raw, err)
	}
}

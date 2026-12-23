package store

import (
	"sort"
	"time"
)

// --- almanac （节气 + 节日标记） ---
//
// Single source for "what special day is this": the 24 solar terms
// (jieqiDate, same computation as important-date jieqi rules) plus
// built-in solar/lunar festivals (lunarToSolar, same table as lunar
// important dates). The frontend only renders marks and owns the
// greeting copy; it never recomputes the calendar.
//
// Priority decides which mark wins when several share a day
// （除夕/春节 > 大节 > 重点节气 > 普通节气/小节日）; the greeting
// uses the highest-priority mark that has copy, the calendar shows
// the highest-priority name in the cell and all names in the tooltip.

type AlmanacMark struct {
	Date     string `json:"date"`     // YYYY-MM-DD (solar)
	Name     string `json:"name"`     // 如 冬至 / 中秋节
	Kind     string `json:"kind"`     // jieqi | festival
	Priority int    `json:"priority"` // higher wins on the same day
}

type almanacFestival struct {
	name     string
	priority int
	// exactly one rule form is used
	month, day   int // solar fixed date
	lunarMonth   int // lunar fixed date (with lunarDay)
	lunarDay     int
	nthWeekday   bool // month + weekday(0=周一..6=周日) + nth
	weekday, nth int
	chuxi        bool // 除夕 (day before 正月初一 of next lunar year)
}

var almanacFestivals = []almanacFestival{
	{name: "元旦", priority: 90, month: 1, day: 1},
	{name: "妇女节", priority: 40, month: 3, day: 8},
	{name: "劳动节", priority: 85, month: 5, day: 1},
	{name: "母亲节", priority: 60, month: 5, nthWeekday: true, weekday: 6, nth: 2},
	{name: "儿童节", priority: 45, month: 6, day: 1},
	{name: "父亲节", priority: 60, month: 6, nthWeekday: true, weekday: 6, nth: 3},
	{name: "国庆节", priority: 90, month: 10, day: 1},
	{name: "平安夜", priority: 60, month: 12, day: 24},
	{name: "圣诞节", priority: 65, month: 12, day: 25},
	{name: "跨年夜", priority: 75, month: 12, day: 31},

	{name: "春节", priority: 100, lunarMonth: 1, lunarDay: 1},
	{name: "元宵节", priority: 80, lunarMonth: 1, lunarDay: 15},
	{name: "龙抬头", priority: 35, lunarMonth: 2, lunarDay: 2},
	{name: "端午节", priority: 88, lunarMonth: 5, lunarDay: 5},
	{name: "七夕", priority: 65, lunarMonth: 7, lunarDay: 7},
	{name: "中元节", priority: 30, lunarMonth: 7, lunarDay: 15},
	{name: "中秋节", priority: 92, lunarMonth: 8, lunarDay: 15},
	{name: "重阳节", priority: 70, lunarMonth: 9, lunarDay: 9},
	{name: "腊八节", priority: 55, lunarMonth: 12, lunarDay: 8},
	{name: "小年", priority: 60, lunarMonth: 12, lunarDay: 23},
	{name: "除夕", priority: 99, chuxi: true},
}

// jieqiPriority: 四立/二分二至/清明 are the headline terms.
func jieqiPriority(name string) int {
	switch name {
	case "清明":
		return 87
	case "冬至":
		return 86
	case "立春":
		return 84
	case "春分", "夏至", "秋分":
		return 78
	case "立夏", "立秋", "立冬":
		return 72
	}
	return 50
}

// AlmanacMarks returns every jieqi/festival mark whose solar date
// falls in the given solar year, sorted by date then priority desc.
// Lunar festivals are resolved for lunar years year-1 and year so
// 腊月/除夕 landing in Jan/Feb of the solar year are included.
// Years outside the lunar table (1900-2100) still get solar terms
// and solar festivals; lunar ones are silently absent.
func AlmanacMarks(year int) []AlmanacMark {
	marks := []AlmanacMark{}
	add := func(date time.Time, name, kind string, priority int) {
		if date.Year() != year {
			return
		}
		marks = append(marks, AlmanacMark{
			Date: date.Format("2006-01-02"), Name: name, Kind: kind, Priority: priority,
		})
	}
	for _, term := range jieqiTerms {
		if date, ok := jieqiDate(term.name, year); ok {
			add(date, term.name, "jieqi", jieqiPriority(term.name))
		}
	}
	for _, f := range almanacFestivals {
		switch {
		case f.chuxi:
			for _, lunarYear := range []int{year - 1, year} {
				if cny, ok := lunarToSolar(lunarYear+1, 1, 1, false); ok {
					add(cny.AddDate(0, 0, -1), f.name, "festival", f.priority)
				}
			}
		case f.lunarMonth > 0:
			for _, lunarYear := range []int{year - 1, year} {
				if date, ok := lunarToSolar(lunarYear, f.lunarMonth, f.lunarDay, false); ok {
					add(date, f.name, "festival", f.priority)
				}
			}
		case f.nthWeekday:
			add(nthWeekdayOfMonth(year, f.month, f.weekday, f.nth), f.name, "festival", f.priority)
		default:
			add(time.Date(year, time.Month(f.month), f.day, 0, 0, 0, 0, time.UTC),
				f.name, "festival", f.priority)
		}
	}
	sort.Slice(marks, func(i, j int) bool {
		if marks[i].Date != marks[j].Date {
			return marks[i].Date < marks[j].Date
		}
		return marks[i].Priority > marks[j].Priority
	})
	return marks
}

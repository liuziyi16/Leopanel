package store

import (
	"database/sql"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// Important dates （重要日期提醒）: rule-based entries — birthdays,
// anniversaries, festivals — each defined by a recurrence rule
// (kind), never by a precomputed solar date:
//
//	kind=solar        month + day                    （公历固定日期）
//	kind=lunar        lunarMonth + lunarDay (+lunarLeap) （农历，如八月十五）
//	kind=nth_weekday  month + weekday + nth          （如母亲节=5月第2个周日）
//	kind=chuxi        除夕 = day before next 春节（正月初一）
//	kind=jieqi        jieqiName                      （节气，如清明）
//
// weekday encoding everywhere (storage, REST, MCP): 0=周一 .. 6=周日
// (so 周日=6). nth is 1..5, or -1 for the last such weekday of the
// month; nth=5 in a month with only four falls back to the fourth.
//
// recurrence=yearly (default) repeats every year; recurrence=none is
// a one-off and requires year (solar year for solar/nth_weekday/
// jieqi, lunar year for lunar/chuxi — chuxi year Y is the 除夕 ending
// lunar year Y). nextDate is the next solar occurrence: yearly
// resolves to the first occurrence >= today (local), one-off always
// to its own date (negative daysRemaining when past).
//
// Edge rules: solar Feb 29 -> Feb 28 in non-leap years; lunar day 30
// in a 29-day month （小月） clamps to 廿九 (the month's last day);
// lunarLeap in a year without that leap month falls back to the
// regular month. Lunar conversion covers lunar years 1900-2100
// (same compressed table as web/src/lunar.ts); outside it nextDate/
// daysRemaining are null. Jieqi dates use a low-precision apparent
// solar-longitude computation (Meeus): the instant is accurate to a
// few minutes, so the resulting Asia/Shanghai (UTC+8) calendar date
// matches published calendars except in the rare case a term falls
// within minutes of midnight CST.

// ErrImportantDateInvalid marks caller-fixable input. The API maps it
// to 400 with the wrapped message.
var ErrImportantDateInvalid = errors.New("invalid important date")

func importantDateInvalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrImportantDateInvalid, fmt.Sprintf(format, args...))
}

// ImportantDate is one rule plus its computed next occurrence. Rule
// fields irrelevant to the kind are null/empty.
type ImportantDate struct {
	ID               int64   `json:"id"`
	Title            string  `json:"title"`      // name, e.g. 妈妈生日 / 中秋节
	Who              string  `json:"who"`        // optional person/relation, e.g. 妈妈
	Type             string  `json:"type"`       // birthday|anniversary|memorial|festival|custom
	Kind             string  `json:"kind"`       // solar|lunar|nth_weekday|chuxi|jieqi
	Recurrence       string  `json:"recurrence"` // yearly|none
	Year             *int    `json:"year"`       // one-off only
	Month            *int    `json:"month"`      // solar / nth_weekday
	Day              *int    `json:"day"`        // solar
	LunarMonth       *int    `json:"lunarMonth"` // lunar
	LunarDay         *int    `json:"lunarDay"`   // lunar
	LunarLeap        bool    `json:"lunarLeap"`  // lunar leap month
	Weekday          *int    `json:"weekday"`    // nth_weekday: 0=周一..6=周日
	Nth              *int    `json:"nth"`        // nth_weekday: 1..5, -1=last
	JieqiName        string  `json:"jieqiName"`  // jieqi: 清明 etc.
	Note             string  `json:"note"`
	Tip              string  `json:"tip"` // optional reminder text, e.g. 记得拍照留念
	RemindDaysBefore int     `json:"remindDaysBefore"`
	NextDate         *string `json:"nextDate"`      // solar YYYY-MM-DD or null
	DaysRemaining    *int    `json:"daysRemaining"` // negative = past one-off
	IsToday          bool    `json:"isToday"`
	CreatedAt        string  `json:"createdAt"`
	UpdatedAt        string  `json:"updatedAt"`
}

// ImportantDateInput is the writable shape (create/update/import).
type ImportantDateInput struct {
	Title            string
	Who              string
	Type             string
	Kind             string
	Recurrence       string
	Year             *int
	Month            *int
	Day              *int
	LunarMonth       *int
	LunarDay         *int
	LunarLeap        bool
	Weekday          *int
	Nth              *int
	JieqiName        string
	Note             string
	Tip              string
	RemindDaysBefore int
}

func (d ImportantDate) input() ImportantDateInput {
	return ImportantDateInput{
		Title: d.Title, Who: d.Who, Type: d.Type, Kind: d.Kind,
		Recurrence: d.Recurrence, Year: d.Year, Month: d.Month, Day: d.Day,
		LunarMonth: d.LunarMonth, LunarDay: d.LunarDay, LunarLeap: d.LunarLeap,
		Weekday: d.Weekday, Nth: d.Nth, JieqiName: d.JieqiName,
		Note: d.Note, Tip: d.Tip, RemindDaysBefore: d.RemindDaysBefore,
	}
}

func intPtr(v int) *int { return &v }

const importantDateSchema = `
CREATE TABLE IF NOT EXISTS important_dates (
	id                 INTEGER PRIMARY KEY AUTOINCREMENT,
	title              TEXT NOT NULL,
	who                TEXT NOT NULL DEFAULT '',
	type               TEXT NOT NULL DEFAULT 'custom',
	kind               TEXT NOT NULL DEFAULT 'solar',
	recurrence         TEXT NOT NULL DEFAULT 'yearly',
	year               INTEGER,
	month              INTEGER,
	day                INTEGER,
	lunar_month        INTEGER,
	lunar_day          INTEGER,
	lunar_leap         INTEGER NOT NULL DEFAULT 0,
	weekday            INTEGER,
	nth                INTEGER,
	jieqi_name         TEXT NOT NULL DEFAULT '',
	note               TEXT NOT NULL DEFAULT '',
	tip                TEXT NOT NULL DEFAULT '',
	remind_days_before INTEGER NOT NULL DEFAULT 7,
	created_at         TEXT NOT NULL DEFAULT '',
	updated_at         TEXT NOT NULL DEFAULT ''
);
`

// EnsureImportantDateTables creates the table if needed (additive;
// also part of the main schema). Idempotent; public methods call it
// themselves so no caller can forget. A pre-release shape of the
// table (fixed `date` column, never shipped) is dropped and
// recreated rather than migrated.
func (s *Store) EnsureImportantDateTables() error {
	var legacy int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('important_dates')
		WHERE name='date'`).Scan(&legacy)
	if err != nil {
		return err
	}
	if legacy > 0 {
		if _, err := s.db.Exec(`DROP TABLE important_dates`); err != nil {
			return err
		}
	}
	if _, err := s.db.Exec(importantDateSchema); err != nil {
		return fmt.Errorf("apply important_dates schema: %w", err)
	}
	return addMissingColumns(s.db, "important_dates")
}

// ValidateImportantDateInput normalizes and validates one rule.
// Shared by REST, MCP, bulk import and backup import. Defaults:
// type "" -> custom, recurrence "" -> yearly, kind "" inferred from
// the rule fields present (lunarMonth -> lunar, jieqiName -> jieqi,
// weekday/nth -> nth_weekday, else solar). Fields irrelevant to the
// kind are cleared; year is cleared for yearly entries.
func ValidateImportantDateInput(in ImportantDateInput) (ImportantDateInput, error) {
	in.Title = strings.TrimSpace(in.Title)
	in.Who = strings.TrimSpace(in.Who)
	in.Type = strings.TrimSpace(in.Type)
	in.Kind = strings.TrimSpace(in.Kind)
	in.Recurrence = strings.TrimSpace(in.Recurrence)
	in.JieqiName = strings.TrimSpace(in.JieqiName)
	in.Note = strings.TrimSpace(in.Note)
	in.Tip = strings.TrimSpace(in.Tip)
	if in.Title == "" {
		return in, importantDateInvalid("标题不能为空")
	}
	if len([]rune(in.Title)) > 100 || len([]rune(in.Who)) > 100 {
		return in, importantDateInvalid("标题/who 过长（最多 100 字）")
	}
	if len([]rune(in.Note)) > 1000 || len([]rune(in.Tip)) > 1000 {
		return in, importantDateInvalid("备注/tip 过长（最多 1000 字）")
	}
	if in.Type == "" {
		in.Type = "custom"
	}
	switch in.Type {
	case "birthday", "anniversary", "memorial", "festival", "custom":
	default:
		return in, importantDateInvalid("type 无效：%q（应为 birthday|anniversary|memorial|festival|custom）", in.Type)
	}
	if in.Recurrence == "" {
		in.Recurrence = "yearly"
	}
	switch in.Recurrence {
	case "yearly", "none":
	default:
		return in, importantDateInvalid("recurrence 无效：%q（应为 yearly|none）", in.Recurrence)
	}
	if in.RemindDaysBefore < 0 || in.RemindDaysBefore > 365 {
		return in, importantDateInvalid("remindDaysBefore 须在 0..365 之间")
	}
	if in.Kind == "" {
		switch {
		case in.LunarMonth != nil || in.LunarDay != nil:
			in.Kind = "lunar"
		case in.JieqiName != "":
			in.Kind = "jieqi"
		case in.Weekday != nil || in.Nth != nil:
			in.Kind = "nth_weekday"
		default:
			in.Kind = "solar"
		}
	}
	if in.Recurrence == "none" {
		if in.Year == nil {
			return in, importantDateInvalid("一次性日期（recurrence=none）必须带 year")
		}
		if *in.Year < lunarMinYear || *in.Year > lunarMaxYear {
			return in, importantDateInvalid("year 须在 %d..%d 之间：%d", lunarMinYear, lunarMaxYear, *in.Year)
		}
	} else {
		in.Year = nil
	}

	// clearRule drops every rule field; each kind re-adds its own.
	month, day := in.Month, in.Day
	lunarMonth, lunarDay, lunarLeap := in.LunarMonth, in.LunarDay, in.LunarLeap
	weekday, nth, jieqiName := in.Weekday, in.Nth, in.JieqiName
	in.Month, in.Day, in.LunarMonth, in.LunarDay = nil, nil, nil, nil
	in.LunarLeap, in.Weekday, in.Nth, in.JieqiName = false, nil, nil, ""

	switch in.Kind {
	case "solar":
		if month == nil || day == nil {
			return in, importantDateInvalid("kind=solar 需要 month 和 day")
		}
		if *month < 1 || *month > 12 {
			return in, importantDateInvalid("month 须在 1..12 之间：%d", *month)
		}
		maxDay := daysInMonth(2000, *month) // leap year: Feb 29 allowed yearly
		if in.Recurrence == "none" {
			maxDay = daysInMonth(*in.Year, *month)
		}
		if *day < 1 || *day > maxDay {
			return in, importantDateInvalid("day 无效：%d 月没有 %d 日", *month, *day)
		}
		in.Month, in.Day = month, day
	case "lunar":
		if lunarMonth == nil || lunarDay == nil {
			return in, importantDateInvalid("kind=lunar 需要 lunarMonth 和 lunarDay")
		}
		if *lunarMonth < 1 || *lunarMonth > 12 || *lunarDay < 1 || *lunarDay > 30 {
			return in, importantDateInvalid("农历月须在 1..12、日须在 1..30：%d-%d", *lunarMonth, *lunarDay)
		}
		in.LunarMonth, in.LunarDay, in.LunarLeap = lunarMonth, lunarDay, lunarLeap
	case "nth_weekday":
		if month == nil || weekday == nil || nth == nil {
			return in, importantDateInvalid("kind=nth_weekday 需要 month、weekday 和 nth")
		}
		if *month < 1 || *month > 12 {
			return in, importantDateInvalid("month 须在 1..12 之间：%d", *month)
		}
		if *weekday < 0 || *weekday > 6 {
			return in, importantDateInvalid("weekday 须在 0..6 之间（0=周一..6=周日）：%d", *weekday)
		}
		if !(*nth == -1 || (*nth >= 1 && *nth <= 5)) {
			return in, importantDateInvalid("nth 须为 1..5 或 -1（最后一个）：%d", *nth)
		}
		in.Month, in.Weekday, in.Nth = month, weekday, nth
	case "chuxi":
		if in.Recurrence == "none" && *in.Year >= lunarMaxYear {
			return in, importantDateInvalid("除夕 year 须在 %d..%d 之间", lunarMinYear, lunarMaxYear-1)
		}
	case "jieqi":
		if _, ok := jieqiByName[jieqiName]; !ok {
			return in, importantDateInvalid("jieqiName 无效：%q（应为 24 节气之一，如 清明）", jieqiName)
		}
		in.JieqiName = jieqiName
	default:
		return in, importantDateInvalid("kind 无效：%q（应为 solar|lunar|nth_weekday|chuxi|jieqi）", in.Kind)
	}
	return in, nil
}

func daysInMonth(year, month int) int {
	return time.Date(year, time.Month(month)+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

func isLeapYear(y int) bool { return y%4 == 0 && (y%100 != 0 || y%400 == 0) }

// importantDateRuleKey is the dedupe identity for bulk/backup import:
// title + kind + rule (incl. recurrence/year).
func importantDateRuleKey(in ImportantDateInput) string {
	parts := []string{strings.TrimSpace(in.Title), in.Kind, in.Recurrence}
	add := func(label string, v *int) {
		if v != nil {
			parts = append(parts, fmt.Sprintf("%s=%d", label, *v))
		}
	}
	add("year", in.Year)
	add("month", in.Month)
	add("day", in.Day)
	add("lunarMonth", in.LunarMonth)
	add("lunarDay", in.LunarDay)
	if in.LunarLeap {
		parts = append(parts, "lunarLeap=1")
	}
	add("weekday", in.Weekday)
	add("nth", in.Nth)
	if in.JieqiName != "" {
		parts = append(parts, "jieqi="+in.JieqiName)
	}
	return strings.Join(parts, "\x00")
}

// --- next occurrence ---

func (d *ImportantDate) computeNext(today time.Time) {
	today = time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
	next, ok := nextOccurrence(d.input(), today)
	if !ok {
		d.NextDate, d.DaysRemaining, d.IsToday = nil, nil, false
		return
	}
	nextStr := next.Format("2006-01-02")
	days := int(next.Sub(today).Hours() / 24)
	d.NextDate = &nextStr
	d.DaysRemaining = &days
	d.IsToday = days == 0
}

// occurrenceInYear resolves the rule for one year (solar year, or
// lunar year for lunar/chuxi). Input assumed validated.
func occurrenceInYear(in ImportantDateInput, year int) (time.Time, bool) {
	switch in.Kind {
	case "solar":
		day := *in.Day
		if *in.Month == 2 && day == 29 && !isLeapYear(year) {
			day = 28
		}
		return time.Date(year, time.Month(*in.Month), day, 0, 0, 0, 0, time.UTC), true
	case "lunar":
		return lunarToSolar(year, *in.LunarMonth, *in.LunarDay, in.LunarLeap)
	case "nth_weekday":
		return nthWeekdayOfMonth(year, *in.Month, *in.Weekday, *in.Nth), true
	case "chuxi":
		// 除夕 ending lunar `year` = day before 正月初一 of year+1.
		cny, ok := lunarToSolar(year+1, 1, 1, false)
		if !ok {
			return time.Time{}, false
		}
		return cny.AddDate(0, 0, -1), true
	case "jieqi":
		return jieqiDate(in.JieqiName, year)
	}
	return time.Time{}, false
}

func nextOccurrence(in ImportantDateInput, today time.Time) (time.Time, bool) {
	if in.Recurrence == "none" {
		if in.Year == nil {
			return time.Time{}, false
		}
		return occurrenceInYear(in, *in.Year)
	}
	// Lunar rules can land in the next solar year （腊月/除夕）, so
	// start one year back; solar rules only need this/next year.
	start := today.Year()
	if in.Kind == "lunar" || in.Kind == "chuxi" {
		start--
	}
	for year := start; year <= start+2; year++ {
		if date, ok := occurrenceInYear(in, year); ok && !date.Before(today) {
			return date, true
		}
	}
	return time.Time{}, false
}

// nthWeekdayOfMonth: weekday 0=周一..6=周日, nth 1..5 or -1 (last).
// nth=5 with only four such weekdays falls back to the fourth.
func nthWeekdayOfMonth(year, month, weekday, nth int) time.Time {
	first := time.Date(year, time.Month(month), 1, 0, 0, 0, 0, time.UTC)
	// Go: Sunday=0..Saturday=6; ours: Monday=0..Sunday=6.
	firstWeekday := (int(first.Weekday()) + 6) % 7
	offset := (weekday - firstWeekday + 7) % 7
	day := 1 + offset
	if nth == -1 {
		for day+7 <= daysInMonth(year, month) {
			day += 7
		}
	} else {
		day += 7 * (nth - 1)
		if day > daysInMonth(year, month) {
			day -= 7
		}
	}
	return time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
}

func sortImportantDates(items []ImportantDate) {
	group := func(d ImportantDate) int {
		switch {
		case d.DaysRemaining == nil:
			return 2
		case *d.DaysRemaining < 0:
			return 1 // past one-offs last
		default:
			return 0
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		gi, gj := group(items[i]), group(items[j])
		if gi != gj {
			return gi < gj
		}
		if items[i].DaysRemaining != nil && items[j].DaysRemaining != nil &&
			*items[i].DaysRemaining != *items[j].DaysRemaining {
			return *items[i].DaysRemaining < *items[j].DaysRemaining
		}
		return items[i].ID < items[j].ID
	})
}

// --- CRUD ---

const importantDateCols = `id, title, who, type, kind, recurrence, year, month, day,
	lunar_month, lunar_day, lunar_leap, weekday, nth, jieqi_name, note, tip,
	remind_days_before, created_at, updated_at`

func scanImportantDate(scan func(...any) error) (ImportantDate, error) {
	var d ImportantDate
	var year, month, day, lunarMonth, lunarDay, weekday, nth sql.NullInt64
	var leap int
	err := scan(&d.ID, &d.Title, &d.Who, &d.Type, &d.Kind, &d.Recurrence,
		&year, &month, &day, &lunarMonth, &lunarDay, &leap, &weekday, &nth,
		&d.JieqiName, &d.Note, &d.Tip, &d.RemindDaysBefore,
		&d.CreatedAt, &d.UpdatedAt)
	if err != nil {
		return d, err
	}
	conv := func(v sql.NullInt64) *int {
		if !v.Valid {
			return nil
		}
		return intPtr(int(v.Int64))
	}
	d.Year, d.Month, d.Day = conv(year), conv(month), conv(day)
	d.LunarMonth, d.LunarDay = conv(lunarMonth), conv(lunarDay)
	d.Weekday, d.Nth = conv(weekday), conv(nth)
	d.LunarLeap = leap != 0
	return d, nil
}

func nullInt(v *int) any {
	if v == nil {
		return nil
	}
	return *v
}

// ListImportantDates returns every entry, next occurrence computed
// against now (local), sorted soonest first, past one-offs last.
func (s *Store) ListImportantDates(now time.Time) ([]ImportantDate, error) {
	if err := s.EnsureImportantDateTables(); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT ` + importantDateCols + ` FROM important_dates ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []ImportantDate{}
	for rows.Next() {
		d, err := scanImportantDate(rows.Scan)
		if err != nil {
			return nil, err
		}
		d.computeNext(now)
		items = append(items, d)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sortImportantDates(items)
	return items, nil
}

// UpcomingImportantDates: 0 <= daysRemaining <= days, soonest first.
func (s *Store) UpcomingImportantDates(now time.Time, days int) ([]ImportantDate, error) {
	all, err := s.ListImportantDates(now)
	if err != nil {
		return nil, err
	}
	out := []ImportantDate{}
	for _, d := range all {
		if d.DaysRemaining != nil && *d.DaysRemaining >= 0 && *d.DaysRemaining <= days {
			out = append(out, d)
		}
	}
	return out, nil
}

func (s *Store) GetImportantDate(id int64, now time.Time) (ImportantDate, error) {
	if err := s.EnsureImportantDateTables(); err != nil {
		return ImportantDate{}, err
	}
	d, err := scanImportantDate(s.db.QueryRow(
		`SELECT `+importantDateCols+` FROM important_dates WHERE id=?`, id).Scan)
	if err == sql.ErrNoRows {
		return ImportantDate{}, ErrNotFound
	}
	if err != nil {
		return ImportantDate{}, err
	}
	d.computeNext(now)
	return d, nil
}

// insertImportantDate assumes validated input + ensured table.
func (s *Store) insertImportantDate(in ImportantDateInput, createdAt, updatedAt string) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO important_dates
		(title, who, type, kind, recurrence, year, month, day, lunar_month,
		 lunar_day, lunar_leap, weekday, nth, jieqi_name, note, tip,
		 remind_days_before, created_at, updated_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		in.Title, in.Who, in.Type, in.Kind, in.Recurrence,
		nullInt(in.Year), nullInt(in.Month), nullInt(in.Day),
		nullInt(in.LunarMonth), nullInt(in.LunarDay), boolInt(in.LunarLeap),
		nullInt(in.Weekday), nullInt(in.Nth), in.JieqiName, in.Note, in.Tip,
		in.RemindDaysBefore, createdAt, updatedAt)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) CreateImportantDate(in ImportantDateInput, now time.Time) (ImportantDate, error) {
	in, err := ValidateImportantDateInput(in)
	if err != nil {
		return ImportantDate{}, err
	}
	if err := s.EnsureImportantDateTables(); err != nil {
		return ImportantDate{}, err
	}
	ts := now.UTC().Format(time.RFC3339)
	id, err := s.insertImportantDate(in, ts, ts)
	if err != nil {
		return ImportantDate{}, err
	}
	return s.GetImportantDate(id, now)
}

func (s *Store) UpdateImportantDate(id int64, in ImportantDateInput, now time.Time) (ImportantDate, error) {
	in, err := ValidateImportantDateInput(in)
	if err != nil {
		return ImportantDate{}, err
	}
	if err := s.EnsureImportantDateTables(); err != nil {
		return ImportantDate{}, err
	}
	res, err := s.db.Exec(`UPDATE important_dates SET
		title=?, who=?, type=?, kind=?, recurrence=?, year=?, month=?, day=?,
		lunar_month=?, lunar_day=?, lunar_leap=?, weekday=?, nth=?,
		jieqi_name=?, note=?, tip=?, remind_days_before=?, updated_at=?
		WHERE id=?`,
		in.Title, in.Who, in.Type, in.Kind, in.Recurrence,
		nullInt(in.Year), nullInt(in.Month), nullInt(in.Day),
		nullInt(in.LunarMonth), nullInt(in.LunarDay), boolInt(in.LunarLeap),
		nullInt(in.Weekday), nullInt(in.Nth), in.JieqiName, in.Note, in.Tip,
		in.RemindDaysBefore, now.UTC().Format(time.RFC3339), id)
	if err != nil {
		return ImportantDate{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ImportantDate{}, ErrNotFound
	}
	return s.GetImportantDate(id, now)
}

func (s *Store) DeleteImportantDate(id int64) error {
	if err := s.EnsureImportantDateTables(); err != nil {
		return err
	}
	res, err := s.db.Exec(`DELETE FROM important_dates WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ImportantDateImportError is one rejected item of a bulk import.
type ImportantDateImportError struct {
	Index int    `json:"index"`
	Title string `json:"title"`
	Error string `json:"error"`
}

// ImportImportantDates bulk-creates entries, deduping by
// title+kind+rule against existing rows and within the batch.
// Invalid items are reported (and counted in skipped), not fatal:
// a knowledge-base sync should land the good rows. Returns the
// created items in input order.
func (s *Store) ImportImportantDates(inputs []ImportantDateInput, now time.Time) (
	created []ImportantDate, skipped int, errs []ImportantDateImportError, err error) {
	if err := s.EnsureImportantDateTables(); err != nil {
		return nil, 0, nil, err
	}
	existing, err := s.ListImportantDates(now)
	if err != nil {
		return nil, 0, nil, err
	}
	seen := map[string]bool{}
	for _, d := range existing {
		if in, verr := ValidateImportantDateInput(d.input()); verr == nil {
			seen[importantDateRuleKey(in)] = true
		}
	}
	created = []ImportantDate{}
	errs = []ImportantDateImportError{}
	ts := now.UTC().Format(time.RFC3339)
	for i, raw := range inputs {
		in, verr := ValidateImportantDateInput(raw)
		if verr != nil {
			skipped++
			msg := strings.TrimPrefix(verr.Error(), ErrImportantDateInvalid.Error()+": ")
			errs = append(errs, ImportantDateImportError{Index: i, Title: raw.Title, Error: msg})
			continue
		}
		key := importantDateRuleKey(in)
		if seen[key] {
			skipped++
			continue
		}
		seen[key] = true
		id, ierr := s.insertImportantDate(in, ts, ts)
		if ierr != nil {
			return created, skipped, errs, ierr
		}
		item, gerr := s.GetImportantDate(id, now)
		if gerr != nil {
			return created, skipped, errs, gerr
		}
		created = append(created, item)
	}
	return created, skipped, errs, nil
}

// --- lunar conversion (port of web/src/lunar.ts) ---
//
// Classic compressed table, one 20-bit integer per lunar year
// 1900-2100: low 4 bits = leap month (0 = none), bit 16 = leap month
// size (1 = 30 days), bits 5-16 = month sizes 正月..腊月 (1 = 30 days).
// Base day 1900-01-31 = lunar 1900 正月初一.

const (
	lunarMinYear = 1900
	lunarMaxYear = 2100
)

var lunarInfo = []int{
	0x04bd8, 0x04ae0, 0x0a570, 0x054d5, 0x0d260, 0x0d950, 0x16554, 0x056a0, 0x09ad0, 0x055d2,
	0x04ae0, 0x0a5b6, 0x0a4d0, 0x0d250, 0x1d255, 0x0b540, 0x0d6a0, 0x0ada2, 0x095b0, 0x14977,
	0x04970, 0x0a4b0, 0x0b4b5, 0x06a50, 0x06d40, 0x1ab54, 0x02b60, 0x09570, 0x052f2, 0x04970,
	0x06566, 0x0d4a0, 0x0ea50, 0x06e95, 0x05ad0, 0x02b60, 0x186e3, 0x092e0, 0x1c8d7, 0x0c950,
	0x0d4a0, 0x1d8a6, 0x0b550, 0x056a0, 0x1a5b4, 0x025d0, 0x092d0, 0x0d2b2, 0x0a950, 0x0b557,
	0x06ca0, 0x0b550, 0x15355, 0x04da0, 0x0a5b0, 0x14573, 0x052b0, 0x0a9a8, 0x0e950, 0x06aa0,
	0x0aea6, 0x0ab50, 0x04b60, 0x0aae4, 0x0a570, 0x05260, 0x0f263, 0x0d950, 0x05b57, 0x056a0,
	0x096d0, 0x04dd5, 0x04ad0, 0x0a4d0, 0x0d4d4, 0x0d250, 0x0d558, 0x0b540, 0x0b6a0, 0x195a6,
	0x095b0, 0x049b0, 0x0a974, 0x0a4b0, 0x0b27a, 0x06a50, 0x06d40, 0x0af46, 0x0ab60, 0x09570,
	0x04af5, 0x04970, 0x064b0, 0x074a3, 0x0ea50, 0x06b58, 0x055c0, 0x0ab60, 0x096d5, 0x092e0,
	0x0c960, 0x0d954, 0x0d4a0, 0x0da50, 0x07552, 0x056a0, 0x0abb7, 0x025d0, 0x092d0, 0x0cab5,
	0x0a950, 0x0b4a0, 0x0baa4, 0x0ad50, 0x055d9, 0x04ba0, 0x0a5b0, 0x15176, 0x052b0, 0x0a930,
	0x07954, 0x06aa0, 0x0ad50, 0x05b52, 0x04b60, 0x0a6e6, 0x0a4e0, 0x0d260, 0x0ea65, 0x0d530,
	0x05aa0, 0x076a3, 0x096d0, 0x04afb, 0x04ad0, 0x0a4d0, 0x1d0b6, 0x0d250, 0x0d520, 0x0dd45,
	0x0b5a0, 0x056d0, 0x055b2, 0x049b0, 0x0a577, 0x0a4b0, 0x0aa50, 0x1b255, 0x06d20, 0x0ada0,
	0x14b63, 0x09370, 0x049f8, 0x04970, 0x064b0, 0x168a6, 0x0ea50, 0x06b20, 0x1a6c4, 0x0aae0,
	0x0a2e0, 0x0d2e3, 0x0c960, 0x0d557, 0x0d4a0, 0x0da50, 0x05d55, 0x056a0, 0x0a6d0, 0x055d4,
	0x052d0, 0x0a9b8, 0x0a950, 0x0b4a0, 0x0b6a6, 0x0ad50, 0x055a0, 0x0aba4, 0x0a5b0, 0x052b0,
	0x0b273, 0x06930, 0x07337, 0x06aa0, 0x0ad50, 0x14b55, 0x04b60, 0x0a570, 0x054e4, 0x0d160,
	0x0e968, 0x0d520, 0x0daa0, 0x16aa6, 0x056d0, 0x04ae0, 0x0a9d4, 0x0a2d0, 0x0d150, 0x0f252,
	0x0d520,
}

func lunarLeapMonth(year int) int { return lunarInfo[year-lunarMinYear] & 0xf }

func lunarLeapDays(year int) int {
	if lunarLeapMonth(year) == 0 {
		return 0
	}
	if lunarInfo[year-lunarMinYear]&0x10000 != 0 {
		return 30
	}
	return 29
}

func lunarMonthDays(year, month int) int {
	if lunarInfo[year-lunarMinYear]&(0x10000>>month) != 0 {
		return 30
	}
	return 29
}

func lunarYearDays(year int) int {
	sum := 348
	for bit := 0x8000; bit > 0x8; bit >>= 1 {
		if lunarInfo[year-lunarMinYear]&bit != 0 {
			sum++
		}
	}
	return sum + lunarLeapDays(year)
}

// lunarToSolar converts lunar Y-M-D to the solar date (UTC midnight).
// leap asks for the leap month; a year without that leap month falls
// back to the regular month. Day 30 clamps to the month's last day
// (29 in a 小月）.
func lunarToSolar(year, month, day int, leap bool) (time.Time, bool) {
	if year < lunarMinYear || year > lunarMaxYear || month < 1 || month > 12 || day < 1 || day > 30 {
		return time.Time{}, false
	}
	offset := 0
	for y := lunarMinYear; y < year; y++ {
		offset += lunarYearDays(y)
	}
	leapMonth := lunarLeapMonth(year)
	for m := 1; m < month; m++ {
		offset += lunarMonthDays(year, m)
		if leapMonth == m {
			offset += lunarLeapDays(year)
		}
	}
	if leap && leapMonth == month {
		offset += lunarMonthDays(year, month)
		if d := lunarLeapDays(year); day > d {
			day = d
		}
	} else if d := lunarMonthDays(year, month); day > d {
		day = d
	}
	offset += day - 1
	base := time.Date(1900, 1, 31, 0, 0, 0, 0, time.UTC)
	return base.AddDate(0, 0, offset), true
}

// --- jieqi （节气） ---
//
// A term falls when the sun's apparent ecliptic longitude crosses a
// multiple of 15° （春分=0°, 清明=15°, ...). We compute the longitude
// with the Meeus low-precision formula (~0.01°, a few minutes of
// time) and bisect for the crossing instant, then take the
// Asia/Shanghai (UTC+8) calendar date. Verified against published
// calendars (e.g. 清明 2024-04-04 / 2025-04-04 / 2026-04-05 /
// 2027-04-05, 立春 2025-02-03, 冬至 2026-12-22).

type jieqiTerm struct {
	name      string
	longitude float64 // apparent solar longitude, degrees
	approxMon int     // approximate month/day, search bracket centre
	approxDay int
}

var jieqiTerms = []jieqiTerm{
	{"小寒", 285, 1, 6}, {"大寒", 300, 1, 20}, {"立春", 315, 2, 4},
	{"雨水", 330, 2, 19}, {"惊蛰", 345, 3, 6}, {"春分", 0, 3, 20},
	{"清明", 15, 4, 5}, {"谷雨", 30, 4, 20}, {"立夏", 45, 5, 6},
	{"小满", 60, 5, 21}, {"芒种", 75, 6, 6}, {"夏至", 90, 6, 21},
	{"小暑", 105, 7, 7}, {"大暑", 120, 7, 23}, {"立秋", 135, 8, 8},
	{"处暑", 150, 8, 23}, {"白露", 165, 9, 8}, {"秋分", 180, 9, 23},
	{"寒露", 195, 10, 8}, {"霜降", 210, 10, 23}, {"立冬", 225, 11, 7},
	{"小雪", 240, 11, 22}, {"大雪", 255, 12, 7}, {"冬至", 270, 12, 22},
}

var jieqiByName = func() map[string]jieqiTerm {
	m := map[string]jieqiTerm{}
	for _, t := range jieqiTerms {
		m[t.name] = t
	}
	return m
}()

// JieqiNames lists the 24 term names in calendar order.
func JieqiNames() []string {
	names := make([]string, len(jieqiTerms))
	for i, t := range jieqiTerms {
		names[i] = t.name
	}
	return names
}

// sunApparentLongitude returns the sun's apparent ecliptic longitude
// in degrees [0,360) for a Julian day (Meeus, low precision).
func sunApparentLongitude(jd float64) float64 {
	t := (jd - 2451545.0) / 36525.0
	l0 := 280.46646 + t*(36000.76983+0.0003032*t)
	m := 357.52911 + t*(35999.05029-0.0001537*t)
	mr := m * math.Pi / 180
	c := (1.914602-t*(0.004817+0.000014*t))*math.Sin(mr) +
		(0.019993-0.000101*t)*math.Sin(2*mr) + 0.000289*math.Sin(3*mr)
	omega := 125.04 - 1934.136*t
	lam := l0 + c - 0.00569 - 0.00478*math.Sin(omega*math.Pi/180)
	lam = math.Mod(lam, 360)
	if lam < 0 {
		lam += 360
	}
	return lam
}

// jieqiDate returns the Asia/Shanghai calendar date of a term in a
// solar year (UTC midnight, date only).
func jieqiDate(name string, year int) (time.Time, bool) {
	term, ok := jieqiByName[name]
	if !ok {
		return time.Time{}, false
	}
	// Signed angular distance to the target, unwrapped to (-180,180];
	// monotonic increasing across the ±12-day bracket.
	diff := func(tm time.Time) float64 {
		jd := float64(tm.Unix())/86400.0 + 2440587.5
		d := math.Mod(sunApparentLongitude(jd)-term.longitude+540, 360) - 180
		return d
	}
	centre := time.Date(year, time.Month(term.approxMon), term.approxDay, 0, 0, 0, 0, time.UTC)
	lo := centre.AddDate(0, 0, -12)
	hi := centre.AddDate(0, 0, 12)
	for i := 0; i < 50; i++ {
		mid := lo.Add(hi.Sub(lo) / 2)
		if diff(mid) < 0 {
			lo = mid
		} else {
			hi = mid
		}
	}
	instant := lo.Add(hi.Sub(lo) / 2)
	cst := instant.Add(8 * time.Hour) // Asia/Shanghai, no DST since 1991
	return time.Date(cst.Year(), cst.Month(), cst.Day(), 0, 0, 0, 0, time.UTC), true
}

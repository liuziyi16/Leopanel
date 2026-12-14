package store

import (
	"errors"
	"testing"
	"time"
)

func ip(v int) *int { return &v }

func dateAt(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 12, 0, 0, 0, time.Local)
}

// nextOf computes the occurrence for a raw input at a fixed today.
func nextOf(t *testing.T, in ImportantDateInput, today time.Time) (string, int, bool) {
	t.Helper()
	normalized, err := ValidateImportantDateInput(in)
	if err != nil {
		t.Fatalf("Validate(%+v): %v", in, err)
	}
	d := ImportantDate{
		Title: normalized.Title, Kind: normalized.Kind,
		Recurrence: normalized.Recurrence, Year: normalized.Year,
		Month: normalized.Month, Day: normalized.Day,
		LunarMonth: normalized.LunarMonth, LunarDay: normalized.LunarDay,
		LunarLeap: normalized.LunarLeap, Weekday: normalized.Weekday,
		Nth: normalized.Nth, JieqiName: normalized.JieqiName,
	}
	d.computeNext(today)
	if d.NextDate == nil {
		return "", 0, d.IsToday
	}
	return *d.NextDate, *d.DaysRemaining, d.IsToday
}

func TestImportantDateNextOccurrence(t *testing.T) {
	cases := []struct {
		name  string
		in    ImportantDateInput
		today time.Time
		next  string
		days  int
	}{
		// solar yearly, incl. cross-year and Feb 29.
		{"solar cross-year", ImportantDateInput{Title: "x", Kind: "solar", Month: ip(1), Day: ip(5)},
			dateAt(2026, 12, 14), "2027-01-05", 22},
		{"solar today", ImportantDateInput{Title: "x", Kind: "solar", Month: ip(12), Day: ip(14)},
			dateAt(2026, 12, 14), "2026-12-14", 0},
		{"solar feb29 non-leap", ImportantDateInput{Title: "x", Kind: "solar", Month: ip(2), Day: ip(29)},
			dateAt(2026, 2, 1), "2026-02-28", 27},
		{"solar feb29 leap", ImportantDateInput{Title: "x", Kind: "solar", Month: ip(2), Day: ip(29)},
			dateAt(2028, 2, 1), "2028-02-29", 28},
		{"solar one-off past", ImportantDateInput{Title: "x", Kind: "solar", Recurrence: "none",
			Year: ip(2026), Month: ip(12), Day: ip(1)}, dateAt(2026, 12, 14), "2026-12-01", -13},
		{"solar one-off future", ImportantDateInput{Title: "x", Kind: "solar", Recurrence: "none",
			Year: ip(2027), Month: ip(1), Day: ip(1)}, dateAt(2026, 12, 14), "2027-01-01", 18},

		// lunar: 中秋八月十五 / 春节正月初一 / 腊月 (lands next solar year).
		{"lunar zhongqiu 2026", ImportantDateInput{Title: "中秋节", Kind: "lunar", LunarMonth: ip(8), LunarDay: ip(15)},
			dateAt(2026, 1, 1), "2026-09-25", 267},
		{"lunar zhongqiu next year", ImportantDateInput{Title: "中秋节", Kind: "lunar", LunarMonth: ip(8), LunarDay: ip(15)},
			dateAt(2026, 9, 26), "2027-09-15", 354},
		{"lunar chunjie", ImportantDateInput{Title: "春节", Kind: "lunar", LunarMonth: ip(1), LunarDay: ip(1)},
			dateAt(2026, 1, 1), "2026-02-17", 47},
		{"lunar layue cross solar year", ImportantDateInput{Title: "x", Kind: "lunar", LunarMonth: ip(12), LunarDay: ip(23)},
			dateAt(2026, 12, 14), "2027-01-30", 47},
		// 小月 clamp: 2026 八月 has 29 days, 三十 -> 廿九 = 2026-10-09.
		{"lunar day30 clamp", ImportantDateInput{Title: "x", Kind: "lunar", LunarMonth: ip(8), LunarDay: ip(30)},
			dateAt(2026, 1, 1), "2026-10-09", 281},
		// 冬月三十 in a 冬月小月 year (2020): clamps to 廿九 = 2021-01-12.
		{"lunar dongyue30 clamp", ImportantDateInput{Title: "x", Kind: "lunar", LunarMonth: ip(11), LunarDay: ip(30)},
			dateAt(2020, 6, 1), "2021-01-12", 225},
		// Leap month: 2025 has 闰六月 (starts 2025-07-25); 2026 does
		// not, so it falls back to regular 六月初一 = 2026-07-14.
		{"lunar leap month", ImportantDateInput{Title: "x", Kind: "lunar", LunarMonth: ip(6), LunarDay: ip(1), LunarLeap: true},
			dateAt(2025, 1, 1), "2025-07-25", 205},
		{"lunar leap fallback", ImportantDateInput{Title: "x", Kind: "lunar", LunarMonth: ip(6), LunarDay: ip(1), LunarLeap: true},
			dateAt(2025, 7, 26), "2026-07-14", 353},
		{"lunar one-off", ImportantDateInput{Title: "x", Kind: "lunar", Recurrence: "none",
			Year: ip(2026), LunarMonth: ip(8), LunarDay: ip(15)}, dateAt(2026, 12, 14), "2026-09-25", -80},

		// nth_weekday: 母亲节 5月第2个周日 / 父亲节 6月第3个周日 (weekday 6=周日).
		{"mothers day 2026", ImportantDateInput{Title: "母亲节", Kind: "nth_weekday", Month: ip(5), Weekday: ip(6), Nth: ip(2)},
			dateAt(2026, 1, 1), "2026-05-10", 129},
		{"fathers day 2026", ImportantDateInput{Title: "父亲节", Kind: "nth_weekday", Month: ip(6), Weekday: ip(6), Nth: ip(3)},
			dateAt(2026, 1, 1), "2026-06-21", 171},
		{"mothers day next year", ImportantDateInput{Title: "母亲节", Kind: "nth_weekday", Month: ip(5), Weekday: ip(6), Nth: ip(2)},
			dateAt(2026, 5, 11), "2027-05-09", 363},
		{"nth last monday", ImportantDateInput{Title: "x", Kind: "nth_weekday", Month: ip(12), Weekday: ip(0), Nth: ip(-1)},
			dateAt(2026, 12, 1), "2026-12-28", 27},
		// Feb 2026 has only four Mondays; nth=5 falls back to the 4th.
		{"nth 5 fallback", ImportantDateInput{Title: "x", Kind: "nth_weekday", Month: ip(2), Weekday: ip(0), Nth: ip(5)},
			dateAt(2026, 1, 1), "2026-02-23", 53},

		// chuxi: day before 春节. CNY 2026-02-17 -> 除夕 2026-02-16;
		// CNY 2027-02-06 -> 除夕 2027-02-05.
		{"chuxi 2026", ImportantDateInput{Title: "除夕", Kind: "chuxi"},
			dateAt(2026, 1, 1), "2026-02-16", 46},
		{"chuxi next", ImportantDateInput{Title: "除夕", Kind: "chuxi"},
			dateAt(2026, 12, 14), "2027-02-05", 53},
		{"chuxi one-off lunar year", ImportantDateInput{Title: "除夕", Kind: "chuxi",
			Recurrence: "none", Year: ip(2026)}, dateAt(2026, 1, 1), "2027-02-05", 400},

		// jieqi: 清明 floats Apr 4/5.
		{"qingming 2026", ImportantDateInput{Title: "清明", Kind: "jieqi", JieqiName: "清明"},
			dateAt(2026, 1, 1), "2026-04-05", 94},
		{"qingming 2025 was apr4", ImportantDateInput{Title: "清明", Kind: "jieqi", JieqiName: "清明",
			Recurrence: "none", Year: ip(2025)}, dateAt(2025, 1, 1), "2025-04-04", 93},
		{"qingming next year", ImportantDateInput{Title: "清明", Kind: "jieqi", JieqiName: "清明"},
			dateAt(2026, 4, 6), "2027-04-05", 364},
		{"dongzhi 2026", ImportantDateInput{Title: "冬至", Kind: "jieqi", JieqiName: "冬至"},
			dateAt(2026, 12, 14), "2026-12-22", 8},
		{"lichun 2025 feb3", ImportantDateInput{Title: "立春", Kind: "jieqi", JieqiName: "立春",
			Recurrence: "none", Year: ip(2025)}, dateAt(2025, 1, 1), "2025-02-03", 33},
	}
	for _, c := range cases {
		next, days, isToday := nextOf(t, c.in, c.today)
		if next != c.next || days != c.days {
			t.Errorf("%s: got next=%s days=%d, want %s/%d", c.name, next, days, c.next, c.days)
		}
		if isToday != (c.days == 0) {
			t.Errorf("%s: isToday=%v, days=%d", c.name, isToday, c.days)
		}
	}
}

func TestJieqiKnownDates2026(t *testing.T) {
	// Published 2026 calendar (Asia/Shanghai).
	want := map[string]string{
		"小寒": "2026-01-05", "大寒": "2026-01-20", "立春": "2026-02-04",
		"雨水": "2026-02-18", "惊蛰": "2026-03-05", "春分": "2026-03-20",
		"清明": "2026-04-05", "谷雨": "2026-04-20", "立夏": "2026-05-05",
		"小满": "2026-05-21", "芒种": "2026-06-05", "夏至": "2026-06-21",
		"小暑": "2026-07-07", "大暑": "2026-07-23", "立秋": "2026-08-07",
		"处暑": "2026-08-23", "白露": "2026-09-07", "秋分": "2026-09-23",
		"寒露": "2026-10-08", "霜降": "2026-10-23", "立冬": "2026-11-07",
		"小雪": "2026-11-22", "大雪": "2026-12-07", "冬至": "2026-12-22",
	}
	if len(JieqiNames()) != 24 {
		t.Fatalf("jieqi count = %d", len(JieqiNames()))
	}
	for name, expect := range want {
		got, ok := jieqiDate(name, 2026)
		if !ok || got.Format("2006-01-02") != expect {
			t.Errorf("%s 2026: got %v ok=%v, want %s", name, got, ok, expect)
		}
	}
}

func TestImportantDateValidation(t *testing.T) {
	bad := []ImportantDateInput{
		{Title: "", Kind: "solar", Month: ip(1), Day: ip(1)},
		{Title: "x", Kind: "weekly"},
		{Title: "x", Kind: "solar"}, // missing month/day
		{Title: "x", Kind: "solar", Month: ip(13), Day: ip(1)},
		{Title: "x", Kind: "solar", Month: ip(2), Day: ip(30)},
		{Title: "x", Kind: "solar", Recurrence: "none", Month: ip(1), Day: ip(1)}, // no year
		{Title: "x", Kind: "solar", Recurrence: "none", Year: ip(2026), Month: ip(2), Day: ip(29)},
		{Title: "x", Kind: "lunar", LunarMonth: ip(13), LunarDay: ip(1)},
		{Title: "x", Kind: "lunar", LunarMonth: ip(8), LunarDay: ip(31)},
		{Title: "x", Kind: "nth_weekday", Month: ip(5), Weekday: ip(7), Nth: ip(2)},
		{Title: "x", Kind: "nth_weekday", Month: ip(5), Weekday: ip(6), Nth: ip(0)},
		{Title: "x", Kind: "jieqi", JieqiName: "不存在"},
		{Title: "x", Kind: "chuxi", Recurrence: "none", Year: ip(2100)},
		{Title: "x", Kind: "solar", Month: ip(1), Day: ip(1), Type: "party"},
		{Title: "x", Kind: "solar", Month: ip(1), Day: ip(1), Recurrence: "monthly"},
		{Title: "x", Kind: "solar", Month: ip(1), Day: ip(1), RemindDaysBefore: 366},
		{Title: "x", Kind: "solar", Month: ip(1), Day: ip(1), RemindDaysBefore: -1},
	}
	for i, in := range bad {
		if _, err := ValidateImportantDateInput(in); !errors.Is(err, ErrImportantDateInvalid) {
			t.Errorf("bad[%d] %+v: err=%v, want ErrImportantDateInvalid", i, in, err)
		}
	}
	// Normalization: kind inference, irrelevant fields cleared,
	// yearly year dropped, defaults applied.
	in, err := ValidateImportantDateInput(ImportantDateInput{
		Title: " 中秋节 ", LunarMonth: ip(8), LunarDay: ip(15),
		Month: ip(9), Day: ip(25), Year: ip(2026), JieqiName: "清明",
	})
	if err != nil {
		t.Fatal(err)
	}
	if in.Kind != "lunar" || in.Type != "custom" || in.Recurrence != "yearly" ||
		in.Month != nil || in.Day != nil || in.Year != nil || in.JieqiName != "" ||
		in.Title != "中秋节" {
		t.Errorf("normalized = %+v", in)
	}
}

func openDateStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestImportantDateCRUDSortUpcoming(t *testing.T) {
	st := openDateStore(t)
	now := dateAt(2026, 12, 14)
	mk := func(in ImportantDateInput) ImportantDate {
		d, err := st.CreateImportantDate(in, now)
		if err != nil {
			t.Fatalf("Create %+v: %v", in, err)
		}
		return d
	}
	past := mk(ImportantDateInput{Title: "过去的一次性", Kind: "solar", Recurrence: "none",
		Year: ip(2026), Month: ip(12), Day: ip(1)})
	soon := mk(ImportantDateInput{Title: "妈妈生日", Who: "妈妈", Type: "birthday", Kind: "lunar",
		LunarMonth: ip(11), LunarDay: ip(10), Tip: "提前订蛋糕", RemindDaysBefore: 7})
	today := mk(ImportantDateInput{Title: "今天", Kind: "solar", Month: ip(12), Day: ip(14)})
	far := mk(ImportantDateInput{Title: "中秋节", Type: "festival", Kind: "lunar",
		LunarMonth: ip(8), LunarDay: ip(15), RemindDaysBefore: 3})
	if soon.Who != "妈妈" || soon.Tip != "提前订蛋糕" || soon.NextDate == nil {
		t.Fatalf("created = %+v", soon)
	}

	list, err := st.ListImportantDates(now)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 4 || list[0].ID != today.ID || list[3].ID != past.ID {
		t.Fatalf("sort order: %+v", list)
	}
	if !list[0].IsToday || *list[3].DaysRemaining >= 0 {
		t.Fatalf("today/past flags: %+v / %+v", list[0], list[3])
	}
	_ = far

	upcoming, err := st.UpcomingImportantDates(now, 30)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range upcoming {
		if *d.DaysRemaining < 0 || *d.DaysRemaining > 30 {
			t.Fatalf("upcoming out of window: %+v", d)
		}
	}
	if len(upcoming) == 0 || upcoming[0].ID != today.ID {
		t.Fatalf("upcoming = %+v", upcoming)
	}

	// Update + delete + not-found.
	upd, err := st.UpdateImportantDate(soon.ID, ImportantDateInput{
		Title: "妈妈生日", Who: "妈妈", Type: "birthday", Kind: "lunar",
		LunarMonth: ip(11), LunarDay: ip(11), RemindDaysBefore: 3,
	}, now)
	if err != nil || *upd.LunarDay != 11 || upd.RemindDaysBefore != 3 {
		t.Fatalf("update = %+v err=%v", upd, err)
	}
	if err := st.DeleteImportantDate(today.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetImportantDate(today.ID, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get deleted err=%v", err)
	}
	if err := st.DeleteImportantDate(today.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete deleted err=%v", err)
	}
}

func TestImportantDateImportDedupe(t *testing.T) {
	st := openDateStore(t)
	now := dateAt(2026, 12, 14)
	batch := []ImportantDateInput{
		{Title: "中秋节", Type: "festival", Kind: "lunar", LunarMonth: ip(8), LunarDay: ip(15)},
		{Title: "母亲节", Type: "festival", Kind: "nth_weekday", Month: ip(5), Weekday: ip(6), Nth: ip(2)},
		{Title: "中秋节", Type: "festival", Kind: "lunar", LunarMonth: ip(8), LunarDay: ip(15), Tip: "批内重复"},
		{Title: "坏条目", Kind: "jieqi", JieqiName: "不存在"},
		{Title: "除夕", Type: "festival", Kind: "chuxi"},
	}
	created, skipped, errs, err := st.ImportImportantDates(batch, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(created) != 3 || skipped != 2 || len(errs) != 1 || errs[0].Index != 3 {
		t.Fatalf("created=%d skipped=%d errs=%+v", len(created), skipped, errs)
	}
	// Re-import is a no-op (all duplicates / invalid).
	created, skipped, _, err = st.ImportImportantDates(batch, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(created) != 0 || skipped != 5 {
		t.Fatalf("re-import created=%d skipped=%d", len(created), skipped)
	}
	// Same title+kind but different rule is not a duplicate.
	created, _, _, err = st.ImportImportantDates([]ImportantDateInput{
		{Title: "中秋节", Kind: "solar", Month: ip(9), Day: ip(25)},
	}, now)
	if err != nil || len(created) != 1 {
		t.Fatalf("different rule created=%d err=%v", len(created), err)
	}
}

func TestImportantDateBackupRoundtrip(t *testing.T) {
	st := openDateStore(t)
	now := dateAt(2026, 12, 14)
	for _, in := range []ImportantDateInput{
		{Title: "妈妈生日", Who: "妈妈", Type: "birthday", Kind: "lunar",
			LunarMonth: ip(8), LunarDay: ip(15), Tip: "订蛋糕", RemindDaysBefore: 7},
		{Title: "清明", Type: "festival", Kind: "jieqi", JieqiName: "清明", RemindDaysBefore: 1},
	} {
		if _, err := st.CreateImportantDate(in, now); err != nil {
			t.Fatal(err)
		}
	}
	_, _, _, dates, err := st.BackupSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	if len(dates) != 2 {
		t.Fatalf("snapshot dates = %+v", dates)
	}

	// Merge into a fresh store, then merge again (dedupe).
	st2 := openDateStore(t)
	res, err := st2.ApplyBackup(BackupData{ImportantDates: dates}, false)
	if err != nil || res.ImportantDates != 2 {
		t.Fatalf("merge res=%+v err=%v", res, err)
	}
	res, err = st2.ApplyBackup(BackupData{ImportantDates: dates}, false)
	if err != nil || res.ImportantDates != 0 || res.SkippedDuplicates != 2 {
		t.Fatalf("re-merge res=%+v err=%v", res, err)
	}
	list, err := st2.ListImportantDates(now)
	if err != nil || len(list) != 2 {
		t.Fatalf("list after merge: %+v err=%v", list, err)
	}
	for _, d := range list {
		if d.Title == "妈妈生日" && (d.Who != "妈妈" || d.Tip != "订蛋糕" ||
			d.Kind != "lunar" || *d.LunarMonth != 8) {
			t.Fatalf("roundtrip lost fields: %+v", d)
		}
	}

	// Old backup (nil field) leaves entries untouched in both modes.
	if _, err := st2.ApplyBackup(BackupData{}, true); err != nil {
		t.Fatal(err)
	}
	if list, _ = st2.ListImportantDates(now); len(list) != 2 {
		t.Fatalf("nil-field replace wiped dates: %+v", list)
	}
	// Replace with an explicit empty set clears them.
	if _, err := st2.ApplyBackup(BackupData{ImportantDates: []ImportantDate{}}, true); err != nil {
		t.Fatal(err)
	}
	if list, _ = st2.ListImportantDates(now); len(list) != 0 {
		t.Fatalf("empty replace kept dates: %+v", list)
	}
}

// A pre-release fixed-date shape of the table is dropped and
// recreated by EnsureImportantDateTables instead of breaking inserts.
func TestImportantDateLegacyTableRecreated(t *testing.T) {
	st := openDateStore(t)
	if _, err := st.db.Exec(`DROP TABLE important_dates;
		CREATE TABLE important_dates (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			title TEXT NOT NULL, date TEXT NOT NULL,
			type TEXT NOT NULL DEFAULT 'custom',
			recurrence TEXT NOT NULL DEFAULT 'yearly',
			lunar INTEGER NOT NULL DEFAULT 0,
			lunar_leap INTEGER NOT NULL DEFAULT 0,
			note TEXT NOT NULL DEFAULT '',
			remind_days_before INTEGER NOT NULL DEFAULT 7,
			created_at TEXT NOT NULL DEFAULT '',
			updated_at TEXT NOT NULL DEFAULT '')`); err != nil {
		t.Fatal(err)
	}
	now := dateAt(2026, 12, 14)
	if _, err := st.CreateImportantDate(ImportantDateInput{
		Title: "除夕", Type: "festival", Kind: "chuxi",
	}, now); err != nil {
		t.Fatalf("create after legacy recreate: %v", err)
	}
	list, err := st.ListImportantDates(now)
	if err != nil || len(list) != 1 || *list[0].NextDate != "2027-02-05" {
		t.Fatalf("list: %+v err=%v", list, err)
	}
}

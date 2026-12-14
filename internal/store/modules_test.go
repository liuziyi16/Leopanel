package store

import (
	"testing"
	"time"
)

func TestDaysLeft(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		notAfter time.Time
		want     int
	}{
		{now.Add(30 * 24 * time.Hour), 30},
		{now.Add(30*24*time.Hour + 23*time.Hour), 31}, // ceil
		{now.Add(15 * 24 * time.Hour), 15},
		{now.Add(23 * time.Hour), 1}, // ceil: <1 day left is 1, not 0
		{now, 0},
		{now.Add(-time.Hour), 0},       // ceil
		{now.Add(-25 * time.Hour), -1}, // ceil
	}
	for _, c := range cases {
		if got := DaysLeft(c.notAfter, now); got != c.want {
			t.Errorf("DaysLeft(%v) = %d, want %d", c.notAfter, got, c.want)
		}
	}
}

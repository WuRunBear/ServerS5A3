package dungeon

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"longheng.io/server/internal/modules/dnf/pvf"
	"longheng.io/server/internal/modules/dnf/worldmap"
)

func TestDayDungeonWeekdayAndServiceDayBoundary(t *testing.T) {
	for offset, event := range []uint16{2418, 2419, 2420, 2421, 2422, 2423, 2424} {
		now := time.Date(2026, 10, 5+offset, 2, 0, 0, 0, time.UTC)
		if got := DayDungeonEvent(now); got != event {
			t.Fatalf("weekday %s: got %d want %d", now, got, event)
		}
	}
	boundary := time.Date(2026, 10, 8, 22, 0, 0, 0, time.UTC)
	if DayDungeonEvent(boundary.Add(-time.Nanosecond)) != 2421 || DayDungeonEvent(boundary) != 2422 {
		t.Fatal("Thursday to Friday changed outside 06:00 UTC+8 boundary")
	}
}

func TestDayDungeonRejectsClosedOrMissingScheduleAndPreservesOthers(t *testing.T) {
	for id, events := range DayDungeonSchedules() {
		path := fmt.Sprintf("dungeon/gcontents/171116_dayofdungeon/chn_daydungeon_%02d.dgn", id-4905)
		doc, err := pvf.Parse(path, fmt.Sprintf("[schedule]\n%d %d\n[/schedule]\n", events[0], events[1]))
		if err != nil {
			t.Fatal(err)
		}
		d := worldmap.ParseDungeon(id, path, doc)
		for weekday := 0; weekday < 7; weekday++ {
			now := time.Date(2026, 10, 5+weekday, 2, 0, 0, 0, time.UTC)
			err := ValidateDayDungeonSchedule(d, now)
			open := int64(DayDungeonEvent(now)) == events[0] || int64(DayDungeonEvent(now)) == events[1]
			if DayDungeonUsesDailyWindow(id) {
				// 02:00 UTC = 10:00 UTC+8, outside the 12:00-24:00 window.
				open = DayDungeonWithinWindow(now)
			}
			if open && err != nil || !open && !errors.Is(err, ErrDayDungeonClosed) {
				t.Fatalf("%d %s: %v", id, now, err)
			}
		}
		d.SourceSections = nil
		if ValidateDayDungeonSchedule(d, time.Now()) == nil {
			t.Fatal("missing PVF schedule accepted")
		}
		d.ID = 316
		if err := ValidateDayDungeonSchedule(d, time.Now()); err != nil {
			t.Fatal("rift entry changed", err)
		}
	}
}

func TestDayDungeonDailyWindowIsTwelveToTwentyFourUTC8(t *testing.T) {
	path := "dungeon/gcontents/171116_dayofdungeon/chn_daydungeon_02.dgn"
	doc, err := pvf.Parse(path, "[schedule]\n2421 2424\n[/schedule]\n")
	if err != nil {
		t.Fatal(err)
	}
	d := worldmap.ParseDungeon(4907, path, doc)
	for _, tc := range []struct {
		at   time.Time
		open bool
	}{
		{time.Date(2026, 12, 9, 3, 59, 59, 0, time.UTC), false}, // 11:59:59 UTC+8, Wednesday
		{time.Date(2026, 12, 9, 4, 0, 0, 0, time.UTC), true},    // 12:00 UTC+8, not a PVF weekday
		{time.Date(2026, 12, 9, 15, 59, 59, 0, time.UTC), true}, // 23:59:59 UTC+8
		{time.Date(2026, 12, 9, 16, 0, 0, 0, time.UTC), false},  // 24:00 UTC+8
	} {
		err := ValidateDayDungeonSchedule(d, tc.at)
		if tc.open && err != nil || !tc.open && !errors.Is(err, ErrDayDungeonClosed) {
			t.Fatalf("%s open=%t: %v", tc.at, tc.open, err)
		}
	}
	if DayDungeonUsesDailyWindow(4906) {
		t.Fatal("daily window leaked to another day dungeon")
	}
	if got := DayDungeonNextWindowBoundary(time.Date(2026, 12, 9, 5, 0, 0, 0, time.UTC)); !got.Equal(time.Date(2026, 12, 9, 16, 0, 0, 0, time.UTC)) {
		t.Fatalf("next boundary = %s", got)
	}
	if got := DayDungeonNextWindowBoundary(time.Date(2026, 12, 9, 17, 0, 0, 0, time.UTC)); !got.Equal(time.Date(2026, 12, 10, 4, 0, 0, 0, time.UTC)) {
		t.Fatalf("next boundary after midnight = %s", got)
	}
}

func TestDayDungeonCharacterEntryLimitAllowsSecondEntryOnThursdayAndSunday(t *testing.T) {
	// 2026-10-05 is Monday; 20:00 UTC+8 is inside 4907's daily window.
	for offset := 0; offset < 7; offset++ {
		now := time.Date(2026, 10, 5+offset, 12, 0, 0, 0, time.UTC)
		want := int64(1)
		if offset == 3 || offset == 6 {
			want = 2
		}
		if got := DayDungeonCharacterEntryLimitAt(4907, now); got != want {
			t.Fatalf("%s: 4907 limit = %d want %d", now, got, want)
		}
		if got := DayDungeonCharacterEntryLimitAt(4908, now); got != 1 {
			t.Fatalf("%s: 4908 limit = %d want 1", now, got)
		}
	}
}

package dungeon

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"longheng.io/server/internal/modules/dnf/premium"
	"longheng.io/server/internal/modules/dnf/pvf"
	"longheng.io/server/internal/modules/dnf/worldmap"
)

var ErrDayDungeonClosed = errors.New("day dungeon is closed on this service day")

// dayDungeonChinaTime is the fixed UTC+8 service timezone (China has no DST).
var dayDungeonChinaTime = time.FixedZone("UTC+8", 8*60*60)

const (
	// dayDungeonDailyWindowStartHour / EndHour are the operator-requested
	// daily window for dungeons listed in DayDungeonUsesDailyWindow:
	// 12:00 through 24:00 UTC+8.
	dayDungeonDailyWindowStartHour = 12
	dayDungeonDailyWindowEndHour   = 24
)

// DayDungeonUsesDailyWindow reports whether this dungeon opens every day in
// the 12:00-24:00 UTC+8 window instead of its PVF weekday pair.
//
// 4907 牛头怪军团 was changed at the operator's request (2026-12-09). The PVF
// [schedule] stays untouched: it remains the identity/integrity check, while
// this server-side policy decides the open state sent to the client and the
// entry gate.
func DayDungeonUsesDailyWindow(id int64) bool {
	return id == 4907
}

// DayDungeonWithinWindow reports whether now is inside 12:00-24:00 UTC+8.
func DayDungeonWithinWindow(now time.Time) bool {
	hour := now.In(dayDungeonChinaTime).Hour()
	return hour >= dayDungeonDailyWindowStartHour && hour < dayDungeonDailyWindowEndHour
}

// DayDungeonNextWindowBoundary returns the next 12:00 or 24:00 UTC+8 after now,
// so an online session can refresh the open table when the window changes.
func DayDungeonNextWindowBoundary(now time.Time) time.Time {
	local := now.In(dayDungeonChinaTime)
	next := time.Date(local.Year(), local.Month(), local.Day(),
		dayDungeonDailyWindowStartHour, 0, 0, 0, dayDungeonChinaTime)
	if !next.After(local) {
		next = time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, dayDungeonChinaTime).Add(24 * time.Hour)
	}
	return next
}

// DayDungeonOpen reports whether one day dungeon is open for the given
// weekday event at now. It does not read the PVF; callers that rely on the
// published schedule must run ValidateDayDungeonSchedule first.
func DayDungeonOpen(id int64, event uint16, now time.Time) bool {
	if DayDungeonUsesDailyWindow(id) {
		return DayDungeonWithinWindow(now)
	}
	for _, scheduled := range DayDungeonSchedules()[id] {
		if scheduled == int64(event) {
			return true
		}
	}
	return false
}

// DayDungeonEvent uses the server's established 06:00 UTC+8 service day.
// The weekday/event correspondence is the published five dgn [schedule]
// pairs combined with the original growthguide's weekday descriptions.
// This is an availability flag; character/account entry counters are separate.
func DayDungeonEvent(now time.Time) uint16 {
	day := time.Unix(premium.ServiceDayID(now)*86400, 0).UTC().Weekday()
	if day == time.Sunday {
		return 2424
	}
	return 2417 + uint16(day)
}

func DayDungeonSchedules() map[int64][]int64 {
	return map[int64][]int64{4906: {2418, 2423}, 4907: {2421, 2424}, 4908: {2420, 2423}, 4909: {2422, 2424}, 4910: {2419, 2423}}
}

func ValidateDayDungeonSchedule(d worldmap.Dungeon, now time.Time) error {
	expected, isDayDungeon := DayDungeonSchedules()[d.ID]
	if !isDayDungeon {
		return nil
	}
	wantPath := fmt.Sprintf("dungeon/gcontents/171116_dayofdungeon/chn_daydungeon_%02d.dgn", d.ID-4905)
	if !strings.EqualFold(strings.ReplaceAll(d.Path, "\\", "/"), wantPath) {
		return fmt.Errorf("day dungeon %d has an unverified PVF path", d.ID)
	}
	var schedule []int64
	for _, section := range d.SourceSections {
		if section.Name != "schedule" || len(section.Scope) != 0 {
			continue
		}
		for _, token := range section.Tokens {
			if token.Kind != pvf.TokenInt {
				return fmt.Errorf("day dungeon %d has malformed schedule", d.ID)
			}
			schedule = append(schedule, token.Int)
		}
	}
	if len(schedule) != len(expected) {
		return fmt.Errorf("day dungeon %d lacks the published schedule", d.ID)
	}
	for i, event := range expected {
		if schedule[i] != event {
			return fmt.Errorf("day dungeon %d schedule differs from published PVF", d.ID)
		}
	}
	if DayDungeonUsesDailyWindow(d.ID) {
		if DayDungeonWithinWindow(now) {
			return nil
		}
		return ErrDayDungeonClosed
	}
	for _, event := range schedule {
		if event == int64(DayDungeonEvent(now)) {
			return nil
		}
	}
	return ErrDayDungeonClosed
}

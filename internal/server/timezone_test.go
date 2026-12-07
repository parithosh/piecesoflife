package server

import (
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/parithosh/piecesoflife/internal/store"
)

func TestAtLocalHour(t *testing.T) {
	kolkata, err := time.LoadLocation("Asia/Kolkata")
	require.NoError(t, err)

	berlin, err := time.LoadLocation("Europe/Berlin")
	require.NoError(t, err)

	tests := []struct {
		name string
		in   time.Time
		hour int
		loc  *time.Location
		want string // formatted in loc
	}{
		{
			name: "UTC instant pinned to IST morning stays on the IST day",
			// 2026-06-30 20:30 UTC == 2026-07-01 02:00 IST → July 1st 10:00 IST.
			in:   time.Date(2026, 6, 30, 20, 30, 0, 0, time.UTC),
			hour: 10,
			loc:  kolkata,
			want: "2026-07-01 10:00",
		},
		{
			name: "same-zone instant keeps its day",
			in:   time.Date(2026, 7, 15, 23, 45, 0, 0, berlin),
			hour: 21,
			loc:  berlin,
			want: "2026-07-15 21:00",
		},
		{
			name: "UTC loc behaves as plain truncation",
			in:   time.Date(2026, 7, 15, 3, 2, 1, 0, time.UTC),
			hour: 9,
			loc:  time.UTC,
			want: "2026-07-15 09:00",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := atLocalHour(tc.in, tc.hour, tc.loc)
			assert.Equal(t, tc.want, got.In(tc.loc).Format("2006-01-02 15:04"))
		})
	}
}

// TestCadenceNextOpenMonthEndInLocalZone pins month-end clamping to the
// circle's calendar. Rounds are read back in UTC, where an Auckland round
// opening on the 31st at 09:00 sits on the 30th; clamping there used to land
// on the 1st of the month after next and skip a month entirely.
func TestCadenceNextOpenMonthEndInLocalZone(t *testing.T) {
	auckland, err := time.LoadLocation("Pacific/Auckland")
	require.NoError(t, err)

	// Next year keeps every slot in the future, so nextIssueOpenTime's
	// "never in the past" clamp stays out of the way.
	y := time.Now().Year() + 1

	tests := []struct {
		frequency string
		last      time.Time
		want      time.Time
	}{
		{"monthly", time.Date(y, 1, 31, 9, 0, 0, 0, auckland), time.Date(y, 3, 0, 9, 0, 0, 0, auckland)}, // last day of February
		{"quarterly", time.Date(y, 3, 31, 9, 0, 0, 0, auckland), time.Date(y, 6, 30, 9, 0, 0, 0, auckland)},
		{"biweekly", time.Date(y, 1, 31, 9, 0, 0, 0, auckland), time.Date(y, 2, 14, 9, 0, 0, 0, auckland)},
	}

	for _, tc := range tests {
		t.Run(tc.frequency, func(t *testing.T) {
			got := cadenceNextOpen(tc.last.UTC(), tc.frequency, auckland)
			assert.True(t, got.Equal(tc.want), "got %v, want %v",
				got.In(auckland), tc.want)
		})
	}
}

func TestSettingsLocationFallback(t *testing.T) {
	srv := &Server{logger: slog.New(slog.NewTextHandler(io.Discard, nil))}

	tests := []struct {
		name     string
		settings *store.Settings
		want     string
	}{
		{name: "nil settings fall back to UTC", settings: nil, want: "UTC"},
		{name: "empty falls back to UTC", settings: &store.Settings{Timezone: ""}, want: "UTC"},
		{name: "invalid falls back to UTC", settings: &store.Settings{Timezone: "Mars/Olympus_Mons"}, want: "UTC"},
		{name: "valid IANA zone resolves", settings: &store.Settings{Timezone: "Asia/Kolkata"}, want: "Asia/Kolkata"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			loc := srv.settingsLocation(t.Context(), tc.settings)
			assert.Equal(t, tc.want, loc.String())
		})
	}
}

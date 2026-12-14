package api

import (
	"net/http/httptest"
	"testing"
	"time"
)

func TestDashboardTimeZone(t *testing.T) {
	var got string
	s := New("", nil, func(now time.Time) (any, error) {
		got = now.Location().String()
		return nil, nil
	})
	for query, want := range map[string]string{
		"?tz=Asia/Tokyo": "Asia/Tokyo",
		"":               time.Local.String(),
		"?tz=nonsense":   time.Local.String(),
	} {
		s.handleDashboard(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/v1/dashboard"+query, nil))
		if got != want {
			t.Errorf("%q: location %q, want %q", query, got, want)
		}
	}
}

package weather

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gustavoz65/jarvis-agent/internal/apperr"
)

const cities = `{"results":[{"name":"Paris","latitude":48.85,"longitude":2.35,"country_code":"FR","timezone":"Europe/Paris","country":"França","admin1":"Ilha de França"},
	{"name":"Paris","latitude":33.66,"longitude":-95.55,"country_code":"US","timezone":"America/Chicago","country":"Estados Unidos","admin1":"Texas"}]}`

const forecast = `{"current":{"time":"2026-12-29T22:30","temperature_2m":27.0,"apparent_temperature":32.1,"relative_humidity_2m":81,"weather_code":0,"is_day":0,"wind_speed_10m":5.0},
	"daily":{"time":["2026-12-29","2026-12-30"],"weather_code":[51,95],"temperature_2m_max":[35.2,36.7],"temperature_2m_min":[24.0,25.2],"precipitation_probability_max":[27,24]}}`

func TestAt(t *testing.T) {
	t.Parallel()
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		q := r.URL.Query()
		switch {
		case r.URL.Path == "/v1/search" && q.Get("name") == "Paris":
			_, _ = w.Write([]byte(cities))
		case r.URL.Path == "/v1/search":
			_, _ = w.Write([]byte(`{"generationtime_ms":0.05}`))
		case q.Get("latitude") == "48.8500":
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"error":true,"reason":"too many requests"}`))
		default:
			_, _ = w.Write([]byte(forecast))
		}
	}))
	defer srv.Close()
	s := &Service{HTTP: srv.Client(), Base: srv.URL + "/"}
	for range 2 {
		r, err := s.At(t.Context(), "Paris, téxas")
		if err != nil || r.Place != "Paris, Texas, Estados Unidos" || r.TimeZone != "America/Chicago" || r.Now.Temperature != 27 || r.Now.Daylight || r.Now.Sky != "clear sky" ||
			len(r.Days) != 2 || r.Days[1].Max != 36.7 || r.Days[1].Sky != "thunderstorm" {
			t.Errorf("%+v %v", r, err)
		}
	}
	if asked.Load() != 2 {
		t.Errorf("asked %d times; the second answer was still fresh", asked.Load())
	}
	if _, err := s.At(t.Context(), "Paris"); !errors.Is(err, apperr.ErrUnavailable) || !strings.Contains(err.Error(), "too many requests") {
		t.Errorf("a refusal: %v", err)
	}
	if _, err := s.At(t.Context(), "Nowhere"); !errors.Is(err, apperr.ErrNotFound) {
		t.Errorf("a city that does not exist: %v", err)
	}
}

func TestSky(t *testing.T) {
	t.Parallel()
	for code, want := range map[int]string{0: "céu limpo", 3: "nublado", 45: "neblina", 53: "garoa", 61: "chuva fraca", 65: "chuva forte", 75: "neve", 96: "tempestade", 120: "código 120"} {
		if _, pt := Sky(code); pt != want {
			t.Errorf("%d: %q, want %q", code, pt, want)
		}
	}
}

// JARVIS_LIVE_TEST=1 asks the real service.
func TestLive(t *testing.T) {
	if os.Getenv("JARVIS_LIVE_TEST") == "" {
		t.Skip("JARVIS_LIVE_TEST is not set")
	}
	r, err := (&Service{HTTP: http.DefaultClient}).At(t.Context(), "Cuiabá, Mato Grosso, Brasil")
	b, _ := json.Marshal(r)
	if t.Logf("%s", b); err != nil || r.Place != "Cuiabá, Mato Grosso, Brasil" || r.TimeZone != "America/Cuiaba" || len(r.Days) != MaxDays {
		t.Errorf("%v", err)
	}
}

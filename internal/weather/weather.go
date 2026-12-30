// Package weather tells the weather of a city, with the data of Open-Meteo (https://open-meteo.com,
// CC BY 4.0). It needs no key, and it is free for uses that are not commercial.
package weather

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/gustavoz65/jarvis-agent/internal/apperr"
)

const (
	fresh    = 10 * time.Minute
	maxKept  = 200
	maxReply = 1 << 20
	// MaxDays is how far a forecast goes.
	MaxDays = 7
)

// Report is the weather of a place now and in the next days.
type Report struct {
	Place    string `json:"place"`
	TimeZone string `json:"time_zone"`
	Now      Moment `json:"now"`
	Days     []Day  `json:"days"` // the first is today
}

// Moment is the weather at an hour of the place.
type Moment struct {
	Time        string  `json:"time"`
	Temperature float64 `json:"temperature_c"`
	FeelsLike   float64 `json:"feels_like_c"`
	Humidity    float64 `json:"humidity_percent"`
	Wind        float64 `json:"wind_km_h"`
	Code        int     `json:"code"`
	Sky         string  `json:"sky"`
	Daylight    bool    `json:"daylight"`
}

// Day is the forecast of a day.
type Day struct {
	Date       string  `json:"date"`
	Min        float64 `json:"min_c"`
	Max        float64 `json:"max_c"`
	RainChance float64 `json:"rain_chance_percent"`
	Code       int     `json:"code"`
	Sky        string  `json:"sky"`
}

// Service asks Open-Meteo.
type Service struct {
	HTTP *http.Client
	Base string // of a server of Open-Meteo that is not the public one

	mu   sync.Mutex
	kept map[string]kept
}

type kept struct {
	report Report
	at     time.Time
}

type city struct {
	Name, Country, Admin1, Timezone string
	Code                            string `json:"country_code"`
	Latitude, Longitude             float64
}

func (c city) String() string {
	parts := []string{c.Name}
	for _, p := range []string{c.Admin1, c.Country} {
		if p != "" && p != parts[len(parts)-1] {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, ", ")
}

// At returns the weather of a place, written as "Cuiabá" or "Paris, Texas".
func (s *Service) At(ctx context.Context, place string) (Report, error) {
	key := plain(place)
	s.mu.Lock()
	k, ok := s.kept[key]
	s.mu.Unlock()
	if ok && time.Since(k.at) < fresh {
		return k.report, nil
	}
	c, err := s.find(ctx, place)
	if err != nil {
		return Report{}, err
	}
	r, err := s.forecast(ctx, c)
	if err != nil {
		return Report{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.kept == nil || len(s.kept) >= maxKept {
		s.kept = map[string]kept{}
	}
	s.kept[key] = kept{r, time.Now()}
	return r, nil
}

// find searches the name before the first comma. What comes after chooses between cities with that name.
func (s *Service) find(ctx context.Context, place string) (city, error) {
	name, rest, _ := strings.Cut(place, ",")
	if name = strings.TrimSpace(name); name == "" {
		return city{}, apperr.Invalidf("say a city")
	}
	var found struct{ Results []city }
	q := url.Values{"name": {name}, "count": {"20"}, "language": {"pt"}, "format": {"json"}}
	if err := s.get(ctx, "https://geocoding-api.open-meteo.com", "/v1/search", q, &found); err != nil {
		return city{}, err
	}
	if len(found.Results) == 0 {
		return city{}, apperr.NotFoundf("there is no city %q", name)
	}
	best, most := found.Results[0], 0
	for _, c := range found.Results {
		score := 0
		for part := range strings.SplitSeq(rest, ",") {
			if p := plain(part); p != "" && (p == plain(c.Admin1) || p == plain(c.Country) || p == plain(c.Code)) {
				score++
			}
		}
		if score > most {
			best, most = c, score
		}
	}
	return best, nil
}

func (s *Service) forecast(ctx context.Context, c city) (Report, error) {
	var got struct {
		Current struct {
			Time        string
			Temperature float64 `json:"temperature_2m"`
			FeelsLike   float64 `json:"apparent_temperature"`
			Humidity    float64 `json:"relative_humidity_2m"`
			Wind        float64 `json:"wind_speed_10m"`
			Code        int     `json:"weather_code"`
			IsDay       int     `json:"is_day"`
		}
		Daily struct {
			Time []string
			Code []int     `json:"weather_code"`
			Max  []float64 `json:"temperature_2m_max"`
			Min  []float64 `json:"temperature_2m_min"`
			Rain []float64 `json:"precipitation_probability_max"`
		}
	}
	q := url.Values{"latitude": {coordinate(c.Latitude)}, "longitude": {coordinate(c.Longitude)}, "timezone": {"auto"}, "forecast_days": {strconv.Itoa(MaxDays)},
		"current": {"temperature_2m,apparent_temperature,relative_humidity_2m,wind_speed_10m,weather_code,is_day"},
		"daily":   {"weather_code,temperature_2m_max,temperature_2m_min,precipitation_probability_max"}}
	if err := s.get(ctx, "https://api.open-meteo.com", "/v1/forecast", q, &got); err != nil {
		return Report{}, err
	}
	now, d := got.Current, got.Daily
	if now.Time == "" || len(d.Code) != len(d.Time) || len(d.Max) != len(d.Time) || len(d.Min) != len(d.Time) || len(d.Rain) != len(d.Time) || len(d.Time) == 0 {
		return Report{}, apperr.Unavailablef("the weather service sent an incomplete answer")
	}
	sky, _ := Sky(now.Code)
	r := Report{Place: c.String(), TimeZone: c.Timezone, Now: Moment{now.Time, now.Temperature, now.FeelsLike, now.Humidity, now.Wind, now.Code, sky, now.IsDay == 1}}
	for i, date := range d.Time {
		sky, _ := Sky(d.Code[i])
		r.Days = append(r.Days, Day{date, d.Min[i], d.Max[i], d.Rain[i], d.Code[i], sky})
	}
	return r, nil
}

func (s *Service) get(ctx context.Context, base, path string, q url.Values, out any) error {
	if s.Base != "" {
		base = strings.TrimRight(s.Base, "/")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path+"?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	resp, err := s.HTTP.Do(req)
	if err != nil {
		return apperr.Unavailablef("the weather service did not answer: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		var e struct{ Reason string }
		_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<12)).Decode(&e)
		return apperr.Unavailablef("the weather service answered %s %s", resp.Status, e.Reason)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxReply)).Decode(out); err != nil {
		return apperr.Unavailablef("the weather service sent something else: %v", err)
	}
	return nil
}

func coordinate(v float64) string { return strconv.FormatFloat(v, 'f', 4, 64) }

// plain is a name without capitals and accents.
func plain(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) {
			return -1
		}
		return unicode.ToLower(r)
	}, norm.NFD.String(strings.TrimSpace(s)))
}

// skies are the WMO codes that Open-Meteo uses, up to each one, in English and in Portuguese.
var skies = []struct {
	upTo   int
	en, pt string
}{
	{0, "clear sky", "céu limpo"}, {1, "mostly clear", "poucas nuvens"}, {2, "partly cloudy", "parcialmente nublado"}, {3, "overcast", "nublado"},
	{48, "fog", "neblina"}, {57, "drizzle", "garoa"}, {61, "light rain", "chuva fraca"}, {63, "rain", "chuva"}, {67, "heavy rain", "chuva forte"},
	{77, "snow", "neve"}, {80, "light showers", "pancadas de chuva fracas"}, {81, "showers", "pancadas de chuva"}, {82, "heavy showers", "pancadas de chuva fortes"},
	{86, "snow showers", "pancadas de neve"}, {99, "thunderstorm", "tempestade"},
}

// Sky names a code in English and in Portuguese.
func Sky(code int) (en, pt string) {
	for _, s := range skies {
		if code >= 0 && code <= s.upTo {
			return s.en, s.pt
		}
	}
	return fmt.Sprintf("code %d", code), fmt.Sprintf("código %d", code)
}

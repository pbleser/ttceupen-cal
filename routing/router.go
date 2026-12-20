package routing

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"ttcal/tabt"
)

// ING Eupen coordinates (Vervierser Straße 1, 4700 Eupen)
const (
	INGEupenLat = 50.6317708
	INGEupenLon = 6.0283535
)

// SVG Data URLs for Waze and Google Maps icons
const (
	GoogleMapsIconDataURL = "data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24'%3E%3Cpath fill='%23EA4335' d='M12 2C8.13 2 5 5.13 5 9c0 5.25 7 13 7 13s7-7.75 7-13c0-3.87-3.13-7-7-7z'/%3E%3Ccircle cx='12' cy='9' r='2.5' fill='%23FFFFFF'/%3E%3C/svg%3E"
	WazeIconDataURL       = "data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 32 32'%3E%3Cpath fill='%2333CCFF' d='M26.2 13.5c-.3-4.9-4.3-8.8-9.3-8.8-5.3 0-9.6 4.3-9.6 9.6 0 1.2.2 2.3.6 3.3L6 20.3c-.3.7.2 1.5 1 1.5h1.2c.4 1.7 1.9 3 3.8 3s3.4-1.3 3.8-3h2.4c.4 1.7 1.9 3 3.8 3s3.4-1.3 3.8-3h.4c2.8 0 5-2.2 5-5 0-1.3-.5-2.5-1.4-3.3.2-.8.3-1.6.3-2.5 0-.5 0-1-.1-1.5z'/%3E%3Ccircle cx='11.5' cy='13.5' r='1.5' fill='%23222'/%3E%3Ccircle cx='17.5' cy='13.5' r='1.5' fill='%23222'/%3E%3Cpath d='M13.5 16.5c.5.6 1.2.9 2 .9s1.5-.3 2-.9' stroke='%23222' stroke-width='1.2' stroke-linecap='round' fill='none'/%3E%3Ccircle cx='12' cy='22' r='2' fill='%23222'/%3E%3Ccircle cx='20' cy='22' r='2' fill='%23222'/%3E%3C/svg%3E"
)

// VenueInfo stores geocoded location, driving time, and navigation URLs for a venue.
type VenueInfo struct {
	Address     string  `json:"address"`
	Lat         float64 `json:"lat"`
	Lon         float64 `json:"lon"`
	DurationMin int     `json:"duration_min"` // Rounded to nearest 5 min
	DistanceKm  float64 `json:"distance_km"`
	WazeURL     string  `json:"waze_url"`
	MapsURL     string  `json:"maps_url"`
}

// Router manages geocoding and travel time calculation from ING Eupen.
type Router struct {
	tomtomKey  string
	cachePath  string
	cacheMu    sync.RWMutex
	cache      map[string]*VenueInfo
	httpClient *http.Client
}

// NewRouter initializes the routing engine and loads existing cached venues.
func NewRouter(tomtomKey, cachePath string) *Router {
	r := &Router{
		tomtomKey: strings.TrimSpace(tomtomKey),
		cachePath: cachePath,
		cache:     make(map[string]*VenueInfo),
		httpClient: &http.Client{
			Timeout: 10 * time.Second,
		},
	}
	r.loadCache()
	return r
}

func (r *Router) loadCache() {
	if r.cachePath == "" {
		return
	}
	data, err := os.ReadFile(r.cachePath)
	if err != nil {
		return
	}
	r.cacheMu.Lock()
	defer r.cacheMu.Unlock()
	_ = json.Unmarshal(data, &r.cache)
}

func (r *Router) saveCache() {
	if r.cachePath == "" {
		return
	}
	r.cacheMu.RLock()
	defer r.cacheMu.RUnlock()

	data, err := json.MarshalIndent(r.cache, "", "  ")
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(r.cachePath), 0755)
	_ = os.WriteFile(r.cachePath, data, 0644)
}

// CleanAddress extracts a clean search string from VenueEntry.
func CleanAddress(v *tabt.VenueEntry) (query, cacheKey string) {
	if v == nil {
		return "", ""
	}
	street := strings.TrimSpace(v.Street)
	town := strings.TrimSpace(v.Town)

	// Clean out notes in parenthesis like "(Entrée après nr. 22...)"
	if idx := strings.Index(street, "("); idx != -1 {
		street = strings.TrimSpace(street[:idx])
	}

	var parts []string
	if street != "" {
		parts = append(parts, street)
	}
	if town != "" {
		parts = append(parts, town)
	}

	raw := strings.Join(parts, ", ")
	key := strings.ToLower(strings.TrimSpace(raw))
	return raw, key
}

// GetVenueInfo returns the calculated travel time and navigation links for a venue.
func (r *Router) GetVenueInfo(v *tabt.VenueEntry, matchTime time.Time) *VenueInfo {
	query, key := CleanAddress(v)
	if query == "" {
		return nil
	}

	r.cacheMu.RLock()
	if info, ok := r.cache[key]; ok && info != nil && info.DurationMin > 0 {
		r.cacheMu.RUnlock()
		return info
	}
	r.cacheMu.RUnlock()

	// Geocode destination
	lat, lon, err := r.geocode(query, v)
	if err != nil || (lat == 0 && lon == 0) {
		return nil
	}

	// Calculate driving duration from ING Eupen
	durationMin, distanceKm := r.calculateRoute(lat, lon, matchTime)
	if durationMin <= 0 {
		return nil
	}

	info := &VenueInfo{
		Address:     query,
		Lat:         lat,
		Lon:         lon,
		DurationMin: durationMin,
		DistanceKm:  distanceKm,
		WazeURL:     fmt.Sprintf("https://waze.com/ul?ll=%.6f,%.6f&navigate=yes", lat, lon),
		MapsURL:     fmt.Sprintf("https://www.google.com/maps/search/?api=1&query=%.6f,%.6f", lat, lon),
	}

	r.cacheMu.Lock()
	r.cache[key] = info
	r.cacheMu.Unlock()

	r.saveCache()
	return info
}

// geocode resolves an address to lat/lon using TomTom, with Nominatim fallback.
func (r *Router) geocode(query string, v *tabt.VenueEntry) (float64, float64, error) {
	// 1. Try TomTom Geocoding if key is available
	if r.tomtomKey != "" {
		lat, lon, err := r.geocodeTomTom(query)
		if err == nil && (lat != 0 || lon != 0) {
			return lat, lon, nil
		}
		// If street+town failed, try town only with venue name
		if v != nil && v.Town != "" {
			lat, lon, err = r.geocodeTomTom(v.Town)
			if err == nil && (lat != 0 || lon != 0) {
				return lat, lon, nil
			}
		}
	}

	// 2. Fallback to OpenStreetMap / Nominatim
	lat, lon, err := r.geocodeNominatim(query)
	if err == nil && (lat != 0 || lon != 0) {
		return lat, lon, nil
	}
	if v != nil && v.Town != "" {
		return r.geocodeNominatim(v.Town)
	}

	return 0, 0, fmt.Errorf("geocoding failed for %s", query)
}

func (r *Router) geocodeTomTom(query string) (float64, float64, error) {
	u := fmt.Sprintf("https://api.tomtom.com/search/2/geocode/%s.json?key=%s&countrySet=BE&limit=1",
		url.PathEscape(query), url.QueryEscape(r.tomtomKey))

	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return 0, 0, err
	}
	resp, err := r.httpClient.Do(req)
	if err != nil {
		return 0, 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return 0, 0, fmt.Errorf("tomtom geocode status %d", resp.StatusCode)
	}

	var data struct {
		Results []struct {
			Position struct {
				Lat float64 `json:"lat"`
				Lon float64 `json:"lon"`
			} `json:"position"`
		} `json:"results"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return 0, 0, err
	}
	if len(data.Results) == 0 {
		return 0, 0, fmt.Errorf("no results")
	}
	return data.Results[0].Position.Lat, data.Results[0].Position.Lon, nil
}

func (r *Router) geocodeNominatim(query string) (float64, float64, error) {
	u := fmt.Sprintf("https://nominatim.openstreetmap.org/search?q=%s&format=json&limit=1&countrycodes=be",
		url.QueryEscape(query))

	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return 0, 0, err
	}
	req.Header.Set("User-Agent", "ttceupen-cal/1.0 (table tennis club eupen)")

	resp, err := r.httpClient.Do(req)
	if err != nil {
		return 0, 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return 0, 0, fmt.Errorf("nominatim status %d", resp.StatusCode)
	}

	var results []struct {
		Lat string `json:"lat"`
		Lon string `json:"lon"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&results); err != nil {
		return 0, 0, err
	}
	if len(results) == 0 {
		return 0, 0, fmt.Errorf("no results")
	}

	var lat, lon float64
	_, _ = fmt.Sscanf(results[0].Lat, "%f", &lat)
	_, _ = fmt.Sscanf(results[0].Lon, "%f", &lon)
	return lat, lon, nil
}

// calculateRoute computes the driving time and distance from ING Eupen, rounded to 5 minutes.
func (r *Router) calculateRoute(destLat, destLon float64, matchTime time.Time) (int, float64) {
	// Try TomTom Routing if key is available
	if r.tomtomKey != "" {
		dur, dist, err := r.routeTomTom(destLat, destLon, matchTime)
		if err == nil && dur > 0 {
			rounded := int(math.Round(float64(dur)/60.0/5.0) * 5)
			if rounded < 5 {
				rounded = 5
			}
			return rounded, dist
		}
	}

	// Fallback to OSRM
	dur, dist, err := r.routeOSRM(destLat, destLon)
	if err == nil && dur > 0 {
		rounded := int(math.Round(float64(dur)/60.0/5.0) * 5)
		if rounded < 5 {
			rounded = 5
		}
		return rounded, dist
	}

	return 0, 0
}

func (r *Router) routeTomTom(destLat, destLon float64, matchTime time.Time) (int, float64, error) {
	// Set estimated departure ~45 min before match time if available
	departAt := ""
	if !matchTime.IsZero() {
		depTime := matchTime.Add(-45 * time.Minute)
		departAt = "&departAt=" + url.QueryEscape(depTime.Format("2006-01-02T15:04:05"))
	}

	u := fmt.Sprintf("https://api.tomtom.com/routing/1/calculateRoute/%.6f,%.6f:%.6f,%.6f/json?key=%s%s",
		INGEupenLat, INGEupenLon, destLat, destLon, url.QueryEscape(r.tomtomKey), departAt)

	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return 0, 0, err
	}
	resp, err := r.httpClient.Do(req)
	if err != nil {
		return 0, 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return 0, 0, fmt.Errorf("tomtom route status %d: %s", resp.StatusCode, string(b))
	}

	var data struct {
		Routes []struct {
			Summary struct {
				TravelTimeInSeconds int     `json:"travelTimeInSeconds"`
				LengthInMeters      float64 `json:"lengthInMeters"`
			} `json:"summary"`
		} `json:"routes"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return 0, 0, err
	}
	if len(data.Routes) == 0 {
		return 0, 0, fmt.Errorf("no routes")
	}
	return data.Routes[0].Summary.TravelTimeInSeconds, data.Routes[0].Summary.LengthInMeters / 1000.0, nil
}

func (r *Router) routeOSRM(destLat, destLon float64) (int, float64, error) {
	u := fmt.Sprintf("http://router.project-osrm.org/route/v1/driving/%.6f,%.6f;%%20%.6f,%.6f?overview=false",
		INGEupenLon, INGEupenLat, destLon, destLat)

	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return 0, 0, err
	}
	resp, err := r.httpClient.Do(req)
	if err != nil {
		return 0, 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return 0, 0, fmt.Errorf("osrm status %d", resp.StatusCode)
	}

	var data struct {
		Routes []struct {
			Duration float64 `json:"duration"`
			Distance float64 `json:"distance"`
		} `json:"routes"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return 0, 0, err
	}
	if len(data.Routes) == 0 {
		return 0, 0, fmt.Errorf("no osrm route")
	}
	return int(data.Routes[0].Duration), data.Routes[0].Distance / 1000.0, nil
}

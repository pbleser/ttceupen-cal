package ical

import (
	_ "embed"
	"fmt"
	"html"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"ttcal/routing"
	"ttcal/tabt"
)

//go:embed logo.png
var logoPNG []byte

var (
	reDivNum = regexp.MustCompile(`(?i)(?:Division|Div\.?)\s*([0-9]+[A-Za-z]*)`)
	reNatNum = regexp.MustCompile(`(?i)(?:Nationale|Nat\.?)\s*([0-9]+[A-Za-z]*)`)
)

// Generator builds .ics files from TabT data.
type Generator struct {
	ClubCode       string
	ClubName       string
	CurSeasonName  string
	PrevSeasonName string
	Duration       time.Duration
	Timezone       *time.Location
	DivisionMap    map[int]tabt.TeamEntry // division ID -> TeamEntry
	TeamLetterMap  map[string]tabt.TeamEntry
	CurrentTeams   []string // team letters active in current season
	Router         *routing.Router
}

// NewGenerator creates an iCalendar generator.
func NewGenerator(clubCode, clubName, curSeasonName, prevSeasonName string, currentTeams, allTeams []tabt.TeamEntry, duration time.Duration, router *routing.Router) (*Generator, error) {
	loc, err := time.LoadLocation("Europe/Brussels")
	if err != nil {
		// Fallback to FixedZone (+1 or +2) if tzdata is missing
		loc = time.FixedZone("CET", 3600)
	}

	divMap := make(map[int]tabt.TeamEntry)
	for _, t := range allTeams {
		divMap[t.DivisionId] = t
	}

	teamLetterMap := make(map[string]tabt.TeamEntry)
	var curTeamLetters []string
	for _, t := range currentTeams {
		letter := strings.ToUpper(strings.TrimSpace(t.Team))
		teamLetterMap[letter] = t
		curTeamLetters = append(curTeamLetters, letter)
	}
	sort.Strings(curTeamLetters)

	return &Generator{
		ClubCode:       clubCode,
		ClubName:       clubName,
		CurSeasonName:  curSeasonName,
		PrevSeasonName: prevSeasonName,
		Duration:       duration,
		Timezone:       loc,
		DivisionMap:    divMap,
		TeamLetterMap:  teamLetterMap,
		CurrentTeams:   curTeamLetters,
		Router:         router,
	}, nil
}

// ExtractShortDivision returns a short code like "2C" from "Division 2C - Prov. Liège - Hommes".
func ExtractShortDivision(divName string) string {
	divName = strings.TrimSpace(divName)
	if m := reDivNum.FindStringSubmatch(divName); len(m) > 1 {
		return m[1]
	}
	if m := reNatNum.FindStringSubmatch(divName); len(m) > 1 {
		return "N" + m[1]
	}
	if strings.HasPrefix(strings.ToLower(divName), "super") {
		return "Super"
	}
	// Fallback: take first part before dash
	parts := strings.Split(divName, "-")
	return strings.TrimSpace(parts[0])
}

// DetermineTeamLetter finds which club team this match belongs to (e.g. "A", "B").
func (g *Generator) DetermineTeamLetter(m tabt.MatchEntry) string {
	var teamName string
	if strings.EqualFold(m.HomeClub, g.ClubCode) {
		teamName = m.HomeTeam
	} else if strings.EqualFold(m.AwayClub, g.ClubCode) {
		teamName = m.AwayTeam
	} else {
		return ""
	}

	// Try extracting suffix letter, e.g. "Eupen A" -> "A"
	parts := strings.Fields(teamName)
	if len(parts) > 0 {
		candidate := strings.ToUpper(parts[len(parts)-1])
		if _, ok := g.TeamLetterMap[candidate]; ok {
			return candidate
		}
	}

	// Try looking up by division ID
	if entry, ok := g.DivisionMap[m.DivisionId]; ok {
		return strings.ToUpper(strings.TrimSpace(entry.Team))
	}

	return ""
}

// IsByeMatch checks whether the match is a Bye round or lacks valid scheduling.
func IsByeMatch(m tabt.MatchEntry) bool {
	if strings.TrimSpace(m.Date) == "" || strings.TrimSpace(m.Time) == "" {
		return true
	}
	if strings.HasPrefix(strings.ToLower(m.HomeTeam), "bye") ||
		strings.HasPrefix(strings.ToLower(m.AwayTeam), "bye") {
		return true
	}
	if m.HomeClub == "-" || m.AwayClub == "-" {
		return true
	}
	return false
}

// FormatLocation builds a clean location string from VenueEntry.
func FormatLocation(v *tabt.VenueEntry) string {
	if v == nil {
		return ""
	}
	var parts []string
	if name := strings.TrimSpace(v.Name); name != "" {
		parts = append(parts, name)
	}
	if street := strings.TrimSpace(v.Street); street != "" {
		parts = append(parts, street)
	}
	if town := strings.TrimSpace(v.Town); town != "" {
		parts = append(parts, town)
	}
	return strings.Join(parts, ", ")
}

// EscapeICalText escapes special characters for iCalendar TEXT property values.
func EscapeICalText(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `;`, `\;`)
	s = strings.ReplaceAll(s, `,`, `\,`)
	s = strings.ReplaceAll(s, "\r\n", `\n`)
	s = strings.ReplaceAll(s, "\n", `\n`)
	s = strings.ReplaceAll(s, "\r", `\n`)
	return s
}

// FoldLine folds lines exceeding 75 octets according to RFC 5545 section 3.1.
func FoldLine(line string) string {
	if len(line) <= 75 {
		return line
	}
	var b strings.Builder
	runes := []rune(line)
	currentLen := 0
	for _, r := range runes {
		rLen := len(string(r))
		if currentLen+rLen > 75 {
			b.WriteString("\r\n ")
			currentLen = 1 // Space counts as 1 octet
		}
		b.WriteRune(r)
		currentLen += rLen
	}
	return b.String()
}

// CleanTeamName standardizes the club team display name (e.g. "Eupen A" -> "TTC Eupen A").
func (g *Generator) CleanTeamName(name, club string) string {
	name = strings.TrimSpace(name)
	if strings.EqualFold(club, g.ClubCode) {
		if strings.HasPrefix(strings.ToLower(name), "eupen ") {
			return g.ClubName + name[5:]
		}
		if strings.EqualFold(name, "eupen") {
			return g.ClubName
		}
	}
	return name
}

// GenerateEvents converts a slice of matches into VEVENT strings.
func (g *Generator) GenerateEvents(matches []tabt.MatchEntry) []string {
	var events []string
	now := time.Now().UTC().Format("20060102T150405Z")

	for _, m := range matches {
		if IsByeMatch(m) {
			continue
		}

		dateTimeStr := fmt.Sprintf("%s %s", strings.TrimSpace(m.Date), strings.TrimSpace(m.Time))
		startTime, err := time.ParseInLocation("2006-01-02 15:04:05", dateTimeStr, g.Timezone)
		if err != nil {
			// Try without seconds if applicable
			startTime, err = time.ParseInLocation("2006-01-02 15:04", dateTimeStr, g.Timezone)
			if err != nil {
				continue
			}
		}

		endTime := startTime.Add(g.Duration)

		// Short division code, e.g. "2C"
		divName := ""
		if tEntry, ok := g.DivisionMap[m.DivisionId]; ok {
			divName = tEntry.DivisionName
		}
		shortDiv := ExtractShortDivision(divName)

		isHome := strings.EqualFold(m.HomeClub, g.ClubCode)
		letter := g.DetermineTeamLetter(m)

		// Short team representation for mobile calendar month views: just the letter, e.g. "A"
		homeSummary := m.HomeTeam
		awaySummary := m.AwayTeam
		if isHome {
			if letter != "" {
				homeSummary = letter
			} else {
				homeSummary = g.CleanTeamName(m.HomeTeam, m.HomeClub)
			}
			awaySummary = m.AwayTeam
		} else {
			homeSummary = m.HomeTeam
			if letter != "" {
				awaySummary = letter
			} else {
				awaySummary = g.CleanTeamName(m.AwayTeam, m.AwayClub)
			}
		}

		// Title / Summary: "[2C] A vs Oupeye A" or "[2C] Pingouin A vs A (4-12)"
		score := strings.TrimSpace(m.Score)
		summary := fmt.Sprintf("[%s] %s vs %s", shortDiv, homeSummary, awaySummary)
		if score != "" {
			summary = fmt.Sprintf("[%s] %s vs %s (%s)", shortDiv, homeSummary, awaySummary, score)
		}

		role := "Auswärtsspiel ✈️"
		if isHome {
			role = "Heimspiel 🏠"
		}

		fullHome := g.CleanTeamName(m.HomeTeam, m.HomeClub)
		fullAway := g.CleanTeamName(m.AwayTeam, m.AwayClub)

		// Location
		locStr := FormatLocation(m.VenueEntry)

		// Description
		var descLines []string
		descLines = append(descLines, fmt.Sprintf("[%s] %s vs %s (%s)", shortDiv, fullHome, fullAway, role))
		if divName != "" {
			descLines = append(descLines, fmt.Sprintf("Spielklasse: %s", divName))
		}
		if m.WeekName != "" {
			descLines = append(descLines, fmt.Sprintf("Spielwoche / Runde: %s", m.WeekName))
		}
		if m.MatchId != "" {
			descLines = append(descLines, fmt.Sprintf("Spiel-ID: %s", m.MatchId))
		}
		if locStr != "" {
			descLines = append(descLines, fmt.Sprintf("Spiellokal: %s", locStr))
		}
		if m.VenueEntry != nil {
			if phone := strings.TrimSpace(m.VenueEntry.Phone); phone != "" {
				descLines = append(descLines, fmt.Sprintf("Telefon: %s", phone))
			}
			if comment := strings.TrimSpace(m.VenueEntry.Comment); comment != "" {
				descLines = append(descLines, fmt.Sprintf("Hallen-Info: %s", comment))
			}
		}
		if score := strings.TrimSpace(m.Score); score != "" {
			descLines = append(descLines, fmt.Sprintf("Ergebnis: %s", score))
		}

		// Estimated travel time and navigation links for away games
		if !isHome && g.Router != nil && m.VenueEntry != nil {
			vInfo := g.Router.GetVenueInfo(m.VenueEntry, startTime)
			if vInfo != nil && vInfo.DurationMin > 0 {
				descLines = append(descLines, fmt.Sprintf("Fahrzeit ab ING Eupen: ca. %d Min.", vInfo.DurationMin))
				if vInfo.WazeURL != "" {
					descLines = append(descLines, fmt.Sprintf("Waze Navigation: %s", vInfo.WazeURL))
				}
				if vInfo.MapsURL != "" {
					descLines = append(descLines, fmt.Sprintf("Google Maps: %s", vInfo.MapsURL))
				}
			}
		}

		uid := m.MatchUniqueId
		if uid == "" {
			uid = m.MatchId
		}
		eventUID := fmt.Sprintf("match-%s@tabt.frenoy.net", uid)

		dtStart := startTime.Format("20060102T150405")
		dtEnd := endTime.Format("20060102T150405")

		var ev strings.Builder
		ev.WriteString("BEGIN:VEVENT\r\n")
		ev.WriteString(FoldLine(fmt.Sprintf("UID:%s", eventUID)) + "\r\n")
		ev.WriteString(FoldLine(fmt.Sprintf("DTSTAMP:%s", now)) + "\r\n")
		ev.WriteString(FoldLine(fmt.Sprintf("DTSTART;TZID=Europe/Brussels:%s", dtStart)) + "\r\n")
		ev.WriteString(FoldLine(fmt.Sprintf("DTEND;TZID=Europe/Brussels:%s", dtEnd)) + "\r\n")
		ev.WriteString(FoldLine(fmt.Sprintf("SUMMARY:%s", EscapeICalText(summary))) + "\r\n")
		if locStr != "" {
			ev.WriteString(FoldLine(fmt.Sprintf("LOCATION:%s", EscapeICalText(locStr))) + "\r\n")
		}
		ev.WriteString(FoldLine(fmt.Sprintf("DESCRIPTION:%s", EscapeICalText(strings.Join(descLines, "\n")))) + "\r\n")
		ev.WriteString("STATUS:CONFIRMED\r\n")
		ev.WriteString("END:VEVENT\r\n")

		events = append(events, ev.String())
	}

	return events
}

// BuildCalendarString packages VEVENTs into a full VCALENDAR with VTIMEZONE.
func BuildCalendarString(calName string, events []string) string {
	var b strings.Builder
	b.WriteString("BEGIN:VCALENDAR\r\n")
	b.WriteString("VERSION:2.0\r\n")
	b.WriteString("PRODID:-//TTC Eupen//TabT Calendar//EN\r\n")
	b.WriteString("CALSCALE:GREGORIAN\r\n")
	b.WriteString("METHOD:PUBLISH\r\n")
	b.WriteString(FoldLine(fmt.Sprintf("X-WR-CALNAME:%s", EscapeICalText(calName))) + "\r\n")
	b.WriteString("X-WR-TIMEZONE:Europe/Brussels\r\n")

	// Standard Europe/Brussels VTIMEZONE definition
	b.WriteString("BEGIN:VTIMEZONE\r\n")
	b.WriteString("TZID:Europe/Brussels\r\n")
	b.WriteString("X-LIC-LOCATION:Europe/Brussels\r\n")
	b.WriteString("BEGIN:DAYLIGHT\r\n")
	b.WriteString("TZOFFSETFROM:+0100\r\n")
	b.WriteString("TZOFFSETTO:+0200\r\n")
	b.WriteString("TZNAME:CEST\r\n")
	b.WriteString("DTSTART:19700329T020000\r\n")
	b.WriteString("RRULE:FREQ=YEARLY;BYMONTH=3;BYDAY=-1SU\r\n")
	b.WriteString("END:DAYLIGHT\r\n")
	b.WriteString("BEGIN:STANDARD\r\n")
	b.WriteString("TZOFFSETFROM:+0200\r\n")
	b.WriteString("TZOFFSETTO:+0100\r\n")
	b.WriteString("TZNAME:CET\r\n")
	b.WriteString("DTSTART:19701025T030000\r\n")
	b.WriteString("RRULE:FREQ=YEARLY;BYMONTH=10;BYDAY=-1SU\r\n")
	b.WriteString("END:STANDARD\r\n")
	b.WriteString("END:VTIMEZONE\r\n")

	for _, ev := range events {
		b.WriteString(ev)
	}

	b.WriteString("END:VCALENDAR\r\n")
	return b.String()
}

// WriteCalendars groups matches by team, generates individual and combined .ics files, and writes them to outDir.
func (g *Generator) WriteCalendars(curMatches, prevMatches []tabt.MatchEntry, outDir string) (map[string]int, error) {
	if err := os.MkdirAll(outDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create output directory %s: %w", outDir, err)
	}

	// Filter valid matches
	var validCur []tabt.MatchEntry
	results := make(map[string]int)
	for _, m := range curMatches {
		if IsByeMatch(m) {
			continue
		}
		validCur = append(validCur, m)
		letter := g.DetermineTeamLetter(m)
		if letter != "" {
			results[fmt.Sprintf("ttc-eupen-%s.ics", strings.ToLower(letter))]++
		}
		results["ttc-eupen-all.ics"]++
	}

	var validPrev []tabt.MatchEntry
	for _, m := range prevMatches {
		if IsByeMatch(m) {
			continue
		}
		validPrev = append(validPrev, m)
	}

	// Helper to sort matches chronologically
	sortChronological := func(ms []tabt.MatchEntry) {
		sort.SliceStable(ms, func(i, j int) bool {
			dtI := ms[i].Date + " " + ms[i].Time
			dtJ := ms[j].Date + " " + ms[j].Time
			return dtI < dtJ
		})
	}

	sortChronological(validCur)
	sortChronological(validPrev)

	// Combine current and previous season for .ics file generation
	combinedAll := append(append([]tabt.MatchEntry{}, validCur...), validPrev...)
	sortChronological(combinedAll)

	teamMatches := make(map[string][]tabt.MatchEntry)
	for _, m := range combinedAll {
		letter := g.DetermineTeamLetter(m)
		if letter != "" {
			teamMatches[letter] = append(teamMatches[letter], m)
		}
	}

	// Generate per-team files for teams active in current season
	for _, letter := range g.CurrentTeams {
		tMatches := teamMatches[letter]
		if len(tMatches) == 0 {
			continue
		}
		sortChronological(tMatches)
		events := g.GenerateEvents(tMatches)

		tEntry := g.TeamLetterMap[letter]
		shortDiv := ExtractShortDivision(tEntry.DivisionName)
		calTitle := fmt.Sprintf("%s %s (%s)", g.ClubName, letter, shortDiv)

		filename := fmt.Sprintf("ttc-eupen-%s.ics", strings.ToLower(letter))
		filePath := filepath.Join(outDir, filename)

		content := BuildCalendarString(calTitle, events)
		if err := os.WriteFile(filePath, []byte(content), 0644); err != nil {
			return nil, fmt.Errorf("failed to write %s: %w", filePath, err)
		}
	}

	// Generate combined file
	allEvents := g.GenerateEvents(combinedAll)
	combinedTitle := fmt.Sprintf("%s - Alle Mannschaften", g.ClubName)
	combinedFilename := "ttc-eupen-all.ics"
	combinedPath := filepath.Join(outDir, combinedFilename)

	content := BuildCalendarString(combinedTitle, allEvents)
	if err := os.WriteFile(combinedPath, []byte(content), 0644); err != nil {
		return nil, fmt.Errorf("failed to write %s: %w", combinedPath, err)
	}

	// Write logo into outDir
	if len(logoPNG) > 0 {
		_ = os.WriteFile(filepath.Join(outDir, "logo.png"), logoPNG, 0644)
	}

	// Generate index.html landing page for GitHub Pages
	_ = g.WriteIndexHTML(outDir, results, validCur, validPrev)

	return results, nil
}

var (
	germanWeekdays = []string{"So.", "Mo.", "Di.", "Mi.", "Do.", "Fr.", "Sa."}
	germanMonths   = []string{"", "Jan.", "Feb.", "März", "Apr.", "Mai", "Juni", "Juli", "Aug.", "Sept.", "Okt.", "Nov.", "Dez."}
)

func ternary(cond bool, a, b string) string {
	if cond {
		return a
	}
	return b
}

func (g *Generator) renderMatchItem(m tabt.MatchEntry) string {
	letter := g.DetermineTeamLetter(m)
	homeTeam := g.CleanTeamName(m.HomeTeam, m.HomeClub)
	awayTeam := g.CleanTeamName(m.AwayTeam, m.AwayClub)

	dateTimeStr := fmt.Sprintf("%s %s", strings.TrimSpace(m.Date), strings.TrimSpace(m.Time))
	t, err := time.ParseInLocation("2006-01-02 15:04:05", dateTimeStr, g.Timezone)
	if err != nil {
		t, _ = time.ParseInLocation("2006-01-02 15:04", dateTimeStr, g.Timezone)
	}
	formattedDate := dateTimeStr
	if !t.IsZero() {
		formattedDate = fmt.Sprintf("%s %02d. %s · %02d:%02d Uhr", germanWeekdays[t.Weekday()], t.Day(), germanMonths[t.Month()], t.Hour(), t.Minute())
	}

	divName := ""
	if tEntry, ok := g.DivisionMap[m.DivisionId]; ok {
		divName = tEntry.DivisionName
	}
	shortDiv := ExtractShortDivision(divName)

	isHome := strings.EqualFold(m.HomeClub, g.ClubCode)
	roleText := "Auswärtsspiel ✈️"
	roleClass := "role-away"
	if isHome {
		roleText = "Heimspiel 🏠"
		roleClass = "role-home"
	}

	score := strings.TrimSpace(m.Score)
	status := "UPCOMING"
	scoreHTML := `<span class="score-badge upcoming">Geplant</span>`

	if score != "" {
		status = "PLAYED"
		outcomeClass := "outcome-neutral"
		outcomeText := score

		scoreParts := strings.Split(strings.Fields(score)[0], "-")
		if len(scoreParts) == 2 {
			hVal, hErr := strconv.Atoi(scoreParts[0])
			aVal, aErr := strconv.Atoi(scoreParts[1])
			if hErr == nil && aErr == nil {
				eupenVal := aVal
				oppVal := hVal
				if isHome {
					eupenVal = hVal
					oppVal = aVal
				}
				if eupenVal > oppVal {
					outcomeClass = "outcome-win"
					outcomeText = fmt.Sprintf("%s (Sieg)", score)
				} else if eupenVal < oppVal {
					outcomeClass = "outcome-loss"
					outcomeText = fmt.Sprintf("%s (Niederlage)", score)
				} else {
					outcomeClass = "outcome-draw"
					outcomeText = fmt.Sprintf("%s (Unentschieden)", score)
				}
			}
		}
		scoreHTML = fmt.Sprintf(`<span class="score-badge %s">%s</span>`, outcomeClass, html.EscapeString(outcomeText))
	}

	locStr := FormatLocation(m.VenueEntry)

	var vInfo *routing.VenueInfo
	if !isHome && g.Router != nil && m.VenueEntry != nil {
		vInfo = g.Router.GetVenueInfo(m.VenueEntry, t)
	}

	travelTag := ""
	if vInfo != nil && vInfo.DurationMin > 0 {
		travelTag = fmt.Sprintf(`<span class="meta-tag travel-tag">🚗 ca. %d Min. ab ING Eupen</span>`, vInfo.DurationMin)
	}

	mapsURL := ""
	wazeURL := ""
	if vInfo != nil {
		mapsURL = vInfo.MapsURL
		wazeURL = vInfo.WazeURL
	} else if m.VenueEntry != nil {
		query := strings.TrimSpace(m.VenueEntry.Name + " " + m.VenueEntry.Street + " " + m.VenueEntry.Town)
		if query != "" {
			mapsURL = "https://www.google.com/maps/search/?api=1&query=" + url.QueryEscape(query)
		}
	}

	var navButtons string
	if wazeURL != "" {
		navButtons += fmt.Sprintf(`<a href="%s" target="_blank" rel="noopener" class="nav-btn waze-btn"><img src="%s" width="16" height="16" alt="Waze"> Waze</a> `,
			wazeURL, routing.WazeIconDataURL)
	}
	if mapsURL != "" {
		navButtons += fmt.Sprintf(`<a href="%s" target="_blank" rel="noopener" class="nav-btn maps-btn"><img src="%s" width="16" height="16" alt="Google Maps"> Maps</a>`,
			mapsURL, routing.GoogleMapsIconDataURL)
	}
	if navButtons != "" {
		navButtons = fmt.Sprintf(`<span class="nav-buttons">%s</span>`, navButtons)
	}

	var extraVenue string
	if m.VenueEntry != nil {
		var parts []string
		if phone := strings.TrimSpace(m.VenueEntry.Phone); phone != "" {
			parts = append(parts, "Tel: "+phone)
		}
		if comment := strings.TrimSpace(m.VenueEntry.Comment); comment != "" {
			parts = append(parts, comment)
		}
		if len(parts) > 0 {
			extraVenue = strings.Join(parts, " · ")
		}
	}

	return fmt.Sprintf(`
          <div class="match-item" data-team="%s" data-status="%s">
            <div class="match-meta">
              <span class="meta-tag team-tag">Mannschaft %s (%s)</span>
              <span class="meta-tag date-tag">%s</span>
              <span class="meta-tag %s">%s</span>
              %s
              %s
            </div>
            <div class="match-teams">
              <span class="team-name %s">%s</span>
              <span class="vs-divider">vs</span>
              <span class="team-name %s">%s</span>
            </div>
            <div class="match-details">
              <div class="match-venue">
                <strong>Spiellokal:</strong> %s %s
                %s
              </div>
              <div class="match-id">Spiel-ID: %s</div>
            </div>
          </div>`,
		letter, status,
		letter, shortDiv,
		html.EscapeString(formattedDate),
		roleClass, roleText,
		travelTag,
		scoreHTML,
		ternary(isHome, "highlight-eupen", ""), html.EscapeString(homeTeam),
		ternary(!isHome, "highlight-eupen", ""), html.EscapeString(awayTeam),
		html.EscapeString(locStr), navButtons,
		ternary(extraVenue != "", fmt.Sprintf(`<div class="venue-extra">%s</div>`, html.EscapeString(extraVenue)), ""),
		html.EscapeString(m.MatchId))
}

func formatSpieltagDates(minT, maxT time.Time) string {
	if minT.IsZero() && maxT.IsZero() {
		return ""
	}
	if minT.IsZero() {
		minT = maxT
	}
	if maxT.IsZero() {
		maxT = minT
	}

	wMin := germanWeekdays[minT.Weekday()]
	wMax := germanWeekdays[maxT.Weekday()]
	mMin := germanMonths[minT.Month()]
	mMax := germanMonths[maxT.Month()]

	// Exactly same day
	if minT.Year() == maxT.Year() && minT.Month() == maxT.Month() && minT.Day() == maxT.Day() {
		return fmt.Sprintf("%s %02d. %s %d", wMin, minT.Day(), mMin, minT.Year())
	}
	// Same month & year, different days: e.g. "Fr. 18. – Sa. 19. Sept. 2026"
	if minT.Year() == maxT.Year() && minT.Month() == maxT.Month() {
		return fmt.Sprintf("%s %02d. – %s %02d. %s %d", wMin, minT.Day(), wMax, maxT.Day(), mMin, minT.Year())
	}
	// Different months, same year: e.g. "Sa. 31. Okt. – So. 01. Nov. 2026"
	if minT.Year() == maxT.Year() {
		return fmt.Sprintf("%s %02d. %s – %s %02d. %s %d", wMin, minT.Day(), mMin, wMax, maxT.Day(), mMax, minT.Year())
	}
	// Different years
	return fmt.Sprintf("%s %02d. %s %d – %s %02d. %s %d", wMin, minT.Day(), mMin, minT.Year(), wMax, maxT.Day(), mMax, maxT.Year())
}

func (g *Generator) renderSpieltagGroups(matches []tabt.MatchEntry) string {
	type Group struct {
		WeekName string
		MinTime  time.Time
		MaxTime  time.Time
		Matches  []tabt.MatchEntry
	}

	var groups []*Group
	groupMap := make(map[string]*Group)

	for _, m := range matches {
		if IsByeMatch(m) {
			continue
		}
		w := strings.TrimSpace(m.WeekName)
		if w == "" {
			w = "Extra"
		}

		dateTimeStr := fmt.Sprintf("%s %s", strings.TrimSpace(m.Date), strings.TrimSpace(m.Time))
		t, err := time.ParseInLocation("2006-01-02 15:04:05", dateTimeStr, g.Timezone)
		if err != nil {
			t, _ = time.ParseInLocation("2006-01-02 15:04", dateTimeStr, g.Timezone)
		}

		grp, exists := groupMap[w]
		if !exists {
			grp = &Group{
				WeekName: w,
				MinTime:  t,
				MaxTime:  t,
			}
			groupMap[w] = grp
			groups = append(groups, grp)
		} else {
			if !t.IsZero() {
				if grp.MinTime.IsZero() || t.Before(grp.MinTime) {
					grp.MinTime = t
				}
				if grp.MaxTime.IsZero() || t.After(grp.MaxTime) {
					grp.MaxTime = t
				}
			}
		}
		grp.Matches = append(grp.Matches, m)
	}

	var b strings.Builder
	for _, grp := range groups {
		dateRange := formatSpieltagDates(grp.MinTime, grp.MaxTime)
		title := fmt.Sprintf("Spieltag %s", grp.WeekName)
		if grp.WeekName == "Extra" {
			title = "Zusätzliche Termine"
		}

		b.WriteString(fmt.Sprintf(`
      <div class="spieltag-group" data-week="%s">
        <div class="spieltag-header">
          <div class="spieltag-header-left">
            <span class="spieltag-pill">%s</span>
            <span class="spieltag-dates">%s</span>
          </div>
          <span class="spieltag-count">%d Spiele</span>
        </div>
        <div class="spieltag-matches">`, grp.WeekName, title, dateRange, len(grp.Matches)))

		for _, m := range grp.Matches {
			b.WriteString(g.renderMatchItem(m))
		}

		b.WriteString(`
        </div>
      </div>`)
	}
	return b.String()
}

// WriteIndexHTML creates a modern, mobile-friendly landing page in outDir.
func (g *Generator) WriteIndexHTML(outDir string, results map[string]int, curMatches, prevMatches []tabt.MatchEntry) error {
	var teamCards strings.Builder

	// Generate cards for current season's active teams
	for _, letter := range g.CurrentTeams {
		tEntry, ok := g.TeamLetterMap[letter]
		if !ok {
			continue
		}
		shortDiv := ExtractShortDivision(tEntry.DivisionName)
		filename := fmt.Sprintf("ttc-eupen-%s.ics", strings.ToLower(letter))
		count := results[filename]

		teamCards.WriteString(fmt.Sprintf(`
      <div class="card">
        <div class="card-header">
          <span class="badge">%s</span>
          <h3>%s %s</h3>
        </div>
        <p class="div-name">%s</p>
        <p class="match-count">%d Saisonspiele (%s)</p>
        <div class="actions">
          <a class="btn primary" href="webcal://pbleser.github.io/ttceupen-cal/%s">Abonnieren (iPhone / Mac / Outlook)</a>
          <a class="btn secondary" href="https://calendar.google.com/calendar/render?cid=https%%3A%%2F%%2Fpbleser.github.io%%2Fttceupen-cal%%2F%s" target="_blank" rel="noopener">Google Kalender</a>
          <a class="btn outline" href="#spiele" onclick="selectTeam('%s')">Kommende Spiele im Browser</a>
          <a class="btn text" href="%s" download>Kalenderdatei (.ics)</a>
        </div>
      </div>`,
			shortDiv, g.ClubName, letter, tEntry.DivisionName, count, g.CurSeasonName, filename, filename, letter, filename))
	}

	allCount := results["ttc-eupen-all.ics"]

	// Team filter pills: compact format "Alle", "A (2C)", "B (3E)" ...
	var teamPills strings.Builder
	teamPills.WriteString(`<button class="pill team-filter-btn active" data-team="ALL" onclick="setTeamFilter('ALL', this)">Alle</button>`)
	for _, letter := range g.CurrentTeams {
		tEntry := g.TeamLetterMap[letter]
		shortDiv := ExtractShortDivision(tEntry.DivisionName)
		teamPills.WriteString(fmt.Sprintf(`
        <button class="pill team-filter-btn" data-team="%s" onclick="setTeamFilter('%s', this)">%s (%s)</button>`,
			letter, letter, letter, shortDiv))
	}

	// Build current season Spieltag groups
	curMatchGroups := g.renderSpieltagGroups(curMatches)

	// Build previous season archive Spieltag groups
	var archiveBlock strings.Builder
	if len(prevMatches) > 0 {
		prevGroups := g.renderSpieltagGroups(prevMatches)
		archiveBlock.WriteString(fmt.Sprintf(`
    <!-- Archive Section for Previous Season -->
    <section class="archive-section">
      <details class="archive-box">
        <summary class="archive-summary">
          <div class="archive-summary-title">
            <span class="archive-icon">📁</span>
            <strong>Archiv: Saison %s</strong>
            <span class="archive-badge">%d Spiele</span>
          </div>
          <span class="archive-hint">Klicken zum Öffnen / Schließen ▼</span>
        </summary>
        <div class="archive-content">
          <p class="archive-desc">Ergebnisse und Spielberichte der vorherigen Saison %s.</p>
          <div class="matches-list archive-list">
            %s
          </div>
        </div>
      </details>
    </section>`, g.PrevSeasonName, len(prevMatches), g.PrevSeasonName, prevGroups))
	}

	htmlContent := fmt.Sprintf(`<!DOCTYPE html>
<html lang="de">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>%s (%s) — Spielpläne & Kalender</title>
  <link rel="icon" type="image/png" href="logo.png">
  <style>
    :root {
      --primary: #1e40af;
      --primary-hover: #1d4ed8;
      --bg: #f8fafc;
      --card-bg: #ffffff;
      --text: #0f172a;
      --text-muted: #64748b;
      --border: #e2e8f0;
      --badge-bg: #dbeafe;
      --badge-text: #1e40af;
      --win-bg: #dcfce7;
      --win-text: #15803d;
      --loss-bg: #fee2e2;
      --loss-text: #b91c1c;
      --draw-bg: #e0f2fe;
      --draw-text: #0369a1;
      --upcoming-bg: #f1f5f9;
      --upcoming-text: #475569;
    }
    @media (prefers-color-scheme: dark) {
      :root {
        --primary: #3b82f6;
        --primary-hover: #60a5fa;
        --bg: #0f172a;
        --card-bg: #1e293b;
        --text: #f8fafc;
        --text-muted: #94a3b8;
        --border: #334155;
        --badge-bg: #1e3a8a;
        --badge-text: #bfdbfe;
        --win-bg: #064e3b;
        --win-text: #a7f3d0;
        --loss-bg: #7f1d1d;
        --loss-text: #fecaca;
        --draw-bg: #0c4a6e;
        --draw-text: #bae6fd;
        --upcoming-bg: #334155;
        --upcoming-text: #cbd5e1;
      }
    }
    * { box-sizing: border-box; margin: 0; padding: 0; }
    body {
      font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, Helvetica, Arial, sans-serif;
      background: var(--bg);
      color: var(--text);
      line-height: 1.5;
      padding: 2rem 1rem;
    }
    .container { max-width: 960px; margin: 0 auto; }
    header { text-align: center; margin-bottom: 2.5rem; }
    .logo { width: 100px; height: 100px; margin-bottom: 1rem; object-fit: contain; }
    h1 { font-size: 2rem; margin-bottom: 0.5rem; }
    .subtitle { color: var(--text-muted); font-size: 1.1rem; }
    .grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(280px, 1fr)); gap: 1.25rem; margin-bottom: 2rem; }
    .card {
      background: var(--card-bg);
      border: 1px solid var(--border);
      border-radius: 12px;
      padding: 1.5rem;
      display: flex;
      flex-direction: column;
      box-shadow: 0 1px 3px rgba(0,0,0,0.05);
    }
    .card.all-teams { border-color: var(--primary); background: linear-gradient(180deg, var(--card-bg), var(--badge-bg)); }
    .card-header { display: flex; align-items: center; justify-content: space-between; margin-bottom: 0.75rem; }
    .card-header h3 { font-size: 1.25rem; }
    .badge {
      background: var(--badge-bg);
      color: var(--badge-text);
      font-weight: 700;
      padding: 0.2rem 0.6rem;
      border-radius: 6px;
      font-size: 0.85rem;
    }
    .div-name { color: var(--text-muted); font-size: 0.95rem; margin-bottom: 0.5rem; }
    .match-count { font-size: 0.85rem; color: var(--text-muted); margin-bottom: 1.25rem; }
    .actions { margin-top: auto; display: flex; flex-direction: column; gap: 0.5rem; }
    .btn {
      display: block;
      text-align: center;
      padding: 0.6rem 1rem;
      border-radius: 8px;
      font-size: 0.9rem;
      font-weight: 600;
      text-decoration: none;
      transition: background 0.15s ease, color 0.15s ease;
      cursor: pointer;
      border: none;
    }
    .btn.primary { background: var(--primary); color: #fff; }
    .btn.primary:hover { background: var(--primary-hover); }
    .btn.secondary { background: var(--border); color: var(--text); }
    .btn.secondary:hover { opacity: 0.85; }
    .btn.outline { background: transparent; border: 1px solid var(--primary); color: var(--primary); }
    .btn.outline:hover { background: var(--badge-bg); }
    .btn.text { color: var(--text-muted); font-size: 0.85rem; }
    .btn.text:hover { color: var(--text); }

    /* Schedule Browser Section */
    .schedule-section {
      background: var(--card-bg);
      border: 1px solid var(--border);
      border-radius: 12px;
      padding: 2rem;
      margin-top: 3rem;
      box-shadow: 0 1px 4px rgba(0,0,0,0.05);
    }
    .schedule-header { margin-bottom: 1.5rem; }
    .schedule-header h2 { font-size: 1.5rem; margin-bottom: 0.25rem; }
    .filter-bar {
      display: flex;
      flex-direction: column;
      gap: 1rem;
      margin-bottom: 1.5rem;
      padding-bottom: 1.5rem;
      border-bottom: 1px solid var(--border);
    }
    .filter-group { display: flex; flex-wrap: wrap; gap: 0.5rem; align-items: center; }
    .filter-label { font-size: 0.85rem; font-weight: 700; color: var(--text-muted); margin-right: 0.5rem; min-width: 80px; }
    .pill {
      background: var(--card-bg);
      color: var(--text);
      border: 1px solid var(--border);
      padding: 0.4rem 0.8rem;
      border-radius: 20px;
      font-size: 0.85rem;
      font-weight: 600;
      cursor: pointer;
      transition: all 0.15s ease;
    }
    .pill:hover { border-color: var(--primary); }
    .pill.active { background: var(--primary); color: #fff; border-color: var(--primary); }
    .filter-stats { font-size: 0.85rem; color: var(--text-muted); margin-bottom: 1rem; }

    /* Spieltag Groups */
    .matches-list { display: flex; flex-direction: column; gap: 1.5rem; }
    .spieltag-group {
      background: var(--bg);
      border: 1px solid var(--border);
      border-radius: 12px;
      overflow: hidden;
      box-shadow: 0 1px 3px rgba(0,0,0,0.03);
      transition: all 0.15s ease;
    }
    .spieltag-header {
      background: var(--card-bg);
      border-bottom: 1px solid var(--border);
      padding: 0.85rem 1.25rem;
      display: flex;
      justify-content: space-between;
      align-items: center;
      flex-wrap: wrap;
      gap: 0.5rem;
    }
    .spieltag-header-left {
      display: flex;
      align-items: center;
      gap: 0.75rem;
      flex-wrap: wrap;
    }
    .spieltag-pill {
      background: var(--primary);
      color: #fff;
      font-weight: 800;
      font-size: 0.8rem;
      padding: 0.25rem 0.65rem;
      border-radius: 6px;
      letter-spacing: 0.02em;
    }
    .spieltag-dates {
      font-size: 0.95rem;
      font-weight: 700;
      color: var(--text);
    }
    .spieltag-count {
      font-size: 0.8rem;
      color: var(--text-muted);
      font-weight: 500;
    }
    .spieltag-matches {
      padding: 1rem;
      display: flex;
      flex-direction: column;
      gap: 0.75rem;
    }
    .match-item {
      background: var(--card-bg);
      border: 1px solid var(--border);
      border-radius: 10px;
      padding: 1rem 1.25rem;
      display: flex;
      flex-direction: column;
      gap: 0.65rem;
      transition: border-color 0.15s ease;
    }
    .match-item:hover { border-color: var(--primary); }
    .match-meta { display: flex; flex-wrap: wrap; gap: 0.5rem; align-items: center; font-size: 0.85rem; }
    .meta-tag {
      background: var(--card-bg);
      border: 1px solid var(--border);
      padding: 0.2rem 0.5rem;
      border-radius: 6px;
      color: var(--text-muted);
    }
    .meta-tag.team-tag { font-weight: 700; color: var(--text); border-color: var(--badge-bg); }
    .meta-tag.date-tag { font-weight: 600; color: var(--text); }
    .meta-tag.role-home { background: var(--badge-bg); color: var(--badge-text); font-weight: 600; }
    .meta-tag.role-away { background: var(--border); color: var(--text); }

    .score-badge {
      padding: 0.25rem 0.65rem;
      border-radius: 6px;
      font-weight: 700;
      font-size: 0.85rem;
      margin-left: auto;
    }
    .score-badge.outcome-win { background: var(--win-bg); color: var(--win-text); }
    .score-badge.outcome-loss { background: var(--loss-bg); color: var(--loss-text); }
    .score-badge.outcome-draw { background: var(--draw-bg); color: var(--draw-text); }
    .score-badge.outcome-neutral { background: var(--border); color: var(--text); }
    .score-badge.upcoming { background: var(--upcoming-bg); color: var(--upcoming-text); font-weight: 500; }

    .match-teams {
      display: flex;
      align-items: center;
      gap: 0.75rem;
      font-size: 1.2rem;
      font-weight: 600;
    }
    .team-name.highlight-eupen { color: var(--primary); font-weight: 800; }
    .vs-divider { color: var(--text-muted); font-size: 0.9rem; font-weight: 400; }

    .match-details {
      display: flex;
      justify-content: space-between;
      align-items: flex-end;
      font-size: 0.85rem;
      color: var(--text-muted);
      border-top: 1px solid var(--border);
      padding-top: 0.75rem;
      flex-wrap: wrap;
      gap: 0.5rem;
    }
    .match-venue { flex: 1; min-width: 260px; line-height: 1.4; }
    .venue-extra { font-size: 0.8rem; margin-top: 0.2rem; color: var(--text-muted); font-style: italic; }
    .nav-buttons {
      display: inline-flex;
      align-items: center;
      gap: 0.4rem;
      margin-left: 0.5rem;
      vertical-align: middle;
    }
    .nav-btn {
      display: inline-flex;
      align-items: center;
      gap: 0.35rem;
      padding: 0.2rem 0.55rem;
      border-radius: 6px;
      font-size: 0.8rem;
      font-weight: 600;
      text-decoration: none;
      transition: all 0.15s ease;
      border: 1px solid var(--border);
      background: var(--card-bg);
      color: var(--text);
    }
    .nav-btn:hover { border-color: var(--primary); background: var(--border); }
    .nav-btn.waze-btn:hover { border-color: #33ccff; }
    .nav-btn.maps-btn:hover { border-color: #ea4335; }
    .nav-btn img { vertical-align: middle; }
    .meta-tag.travel-tag {
      background: #fef3c7;
      color: #92400e;
      border-color: #fde68a;
      font-weight: 700;
    }
    @media (prefers-color-scheme: dark) {
      .meta-tag.travel-tag {
        background: #78350f;
        color: #fef3c7;
        border-color: #92400e;
      }
    }
    .match-id { font-size: 0.75rem; color: var(--text-muted); }

    /* Archive Section */
    .archive-section { margin-top: 2.5rem; }
    .archive-box {
      background: var(--card-bg);
      border: 1px solid var(--border);
      border-radius: 12px;
      overflow: hidden;
      box-shadow: 0 1px 3px rgba(0,0,0,0.04);
    }
    .archive-summary {
      display: flex;
      justify-content: space-between;
      align-items: center;
      padding: 1.25rem 1.5rem;
      cursor: pointer;
      user-select: none;
      font-size: 1.05rem;
      background: var(--bg);
      transition: background 0.15s ease;
    }
    .archive-summary:hover { background: var(--border); }
    .archive-summary-title { display: flex; align-items: center; gap: 0.75rem; }
    .archive-badge {
      background: var(--border);
      color: var(--text-muted);
      font-size: 0.8rem;
      padding: 0.2rem 0.5rem;
      border-radius: 6px;
      font-weight: 600;
    }
    .archive-hint { font-size: 0.85rem; color: var(--text-muted); }
    .archive-content { padding: 1.5rem; border-top: 1px solid var(--border); }
    .archive-desc { color: var(--text-muted); margin-bottom: 1.25rem; font-size: 0.95rem; }

    .help-box {
      background: var(--card-bg);
      border: 1px solid var(--border);
      border-radius: 12px;
      padding: 1.5rem;
      margin-top: 2rem;
    }
    .help-box h2 { font-size: 1.2rem; margin-bottom: 1rem; }
    .help-box ul { padding-left: 1.2rem; }
    .help-box li { margin-bottom: 0.5rem; }
    footer { text-align: center; margin-top: 3rem; color: var(--text-muted); font-size: 0.85rem; }
  </style>
</head>
<body>
  <div class="container">
    <header>
      <img src="logo.png" alt="TTC Eupen Logo" class="logo" width="100" height="100">
      <h1>%s (%s)</h1>
      <p class="subtitle">Abonniere die offiziellen Spielpläne direkt in deinem Smartphone-Kalender oder schaue sie dir im Browser an</p>
    </header>

    <div class="card all-teams" style="margin-bottom: 1.5rem;">
      <div class="card-header">
        <span class="badge">GESAMTER VEREIN</span>
        <h3>Alle Mannschaften (A bis E)</h3>
      </div>
      <p class="div-name">Alle Meisterschaftsspiele aller Eupener Mannschaften in einem Kalender</p>
      <p class="match-count">%d Saisonspiele (%s)</p>
      <div class="actions" style="flex-direction: row; flex-wrap: wrap;">
        <a class="btn primary" style="flex: 1; min-width: 220px;" href="webcal://pbleser.github.io/ttceupen-cal/ttc-eupen-all.ics">Abonnieren (iPhone / Mac / Outlook)</a>
        <a class="btn secondary" style="flex: 1; min-width: 180px;" href="https://calendar.google.com/calendar/render?cid=https%%3A%%2F%%2Fpbleser.github.io%%2Fttceupen-cal%%2Fttc-eupen-all.ics" target="_blank" rel="noopener">Google Kalender</a>
        <a class="btn outline" style="flex: 1; min-width: 180px;" href="#spiele" onclick="selectTeam('ALL')">Kommende Spiele im Browser</a>
        <a class="btn text" href="ttc-eupen-all.ics" download>Kalenderdatei (.ics)</a>
      </div>
    </div>

    <div class="grid">
      %s
    </div>

    <!-- Match Browser Section: Current Season -->
    <section id="spiele" class="schedule-section">
      <div class="schedule-header">
        <h2>📅 Spielplan & Ergebnisse: Saison %s</h2>
        <p class="subtitle">Aktuelle Meisterschaft — Standardmäßig werden kommende Spiele angezeigt</p>
      </div>

      <div class="filter-bar">
        <div class="filter-group">
          <span class="filter-label">Mannschaft:</span>
          %s
        </div>
        <div class="filter-group">
          <span class="filter-label">Status:</span>
          <button class="pill status-filter-btn active" data-status="UPCOMING" onclick="setStatusFilter('UPCOMING', this)">Kommende Spiele</button>
          <button class="pill status-filter-btn" data-status="PLAYED" onclick="setStatusFilter('PLAYED', this)">Ergebnisse</button>
          <button class="pill status-filter-btn" data-status="ALL" onclick="setStatusFilter('ALL', this)">Alle Spiele</button>
        </div>
      </div>

      <div class="filter-stats">
        Zeige <strong id="visible-count">0</strong> Spiele an
      </div>

      <div class="matches-list">
        %s
      </div>
    </section>

    %s

    <div class="help-box">
      <h2>📱 Wie abonniere ich den Kalender auf dem Smartphone?</h2>
      <ul>
        <li><strong>iPhone / iPad (Apple Kalender) :</strong> Tippe einfach auf den blauen Button <em>Abonnieren</em>. Dein iPhone fragt nach Bestätigung und synchronisiert künftige Aktualisierungen, Hallenänderungen und Ergebnisse automatisch.</li>
        <li><strong>Google Kalender / Android :</strong> Tippe auf <em>Google Kalender</em>, oder kopiere den Link des blauen Buttons und füge ihn in Google Kalender im Browser unter <em>Weitere Kalender (+)</em> &gt; <em>Per URL hinzufügen</em> ein.</li>
        <li><strong>Automatische Aktualisierung :</strong> Die Kalender werden zweimal wöchentlich (donnerstags vor dem Spielwochenende für kurzfristige Absagen sowie sonntags nach den Spielen für Ergebnisse) automatisch mit der TabT-Datenbank des Verbands synchronisiert.</li>
      </ul>
    </div>

    <footer>
      Datenquelle: Öffentliche TabT-Schnittstelle des KBTBV / VTTL / AfTT. Automatisch aktualisiert.
    </footer>
  </div>

  <script>
    let currentTeam = 'ALL';
    let currentStatus = 'UPCOMING';

    function updateFilters() {
      const groups = document.querySelectorAll('#spiele .spieltag-group');
      let visibleMatches = 0;
      let visibleGroups = 0;

      groups.forEach(group => {
        const matches = group.querySelectorAll('.match-item');
        let groupVisible = 0;
        matches.forEach(el => {
          const team = el.getAttribute('data-team');
          const status = el.getAttribute('data-status');
          const matchTeam = (currentTeam === 'ALL' || team === currentTeam);
          const matchStatus = (currentStatus === 'ALL' || status === currentStatus);
          if (matchTeam && matchStatus) {
            el.style.display = '';
            groupVisible++;
            visibleMatches++;
          } else {
            el.style.display = 'none';
          }
        });

        if (groupVisible > 0) {
          group.style.display = '';
          visibleGroups++;
        } else {
          group.style.display = 'none';
        }
      });

      const cnt = document.getElementById('visible-count');
      if (cnt) cnt.textContent = visibleMatches;

      // If no upcoming matches are found in this filter, auto-fallback to all
      if (visibleMatches === 0 && currentStatus === 'UPCOMING') {
        const allBtn = document.querySelector('.status-filter-btn[data-status="ALL"]');
        if (allBtn) {
          currentStatus = 'ALL';
          document.querySelectorAll('.status-filter-btn').forEach(b => b.classList.remove('active'));
          allBtn.classList.add('active');
          updateFilters();
        }
      }
    }

    function setTeamFilter(team, btn) {
      currentTeam = team;
      document.querySelectorAll('.team-filter-btn').forEach(b => b.classList.remove('active'));
      if (btn) btn.classList.add('active');
      updateFilters();
    }

    function setStatusFilter(status, btn) {
      currentStatus = status;
      document.querySelectorAll('.status-filter-btn').forEach(b => b.classList.remove('active'));
      if (btn) btn.classList.add('active');
      updateFilters();
    }

    function selectTeam(letter) {
      const btn = document.querySelector('.team-filter-btn[data-team="' + letter + '"]');
      setTeamFilter(letter, btn);
      const spiele = document.getElementById('spiele');
      if (spiele) spiele.scrollIntoView({ behavior: 'smooth' });
    }

    window.addEventListener('load', () => {
      const hash = window.location.hash.toLowerCase();
      if (hash.startsWith('#mannschaft-')) {
        const letter = hash.replace('#mannschaft-', '').toUpperCase();
        selectTeam(letter);
      } else {
        updateFilters();
      }
    });
  </script>
</body>
</html>`, g.ClubName, g.ClubCode, g.ClubName, g.ClubCode, allCount, g.CurSeasonName, teamCards.String(), g.CurSeasonName, teamPills.String(), curMatchGroups, archiveBlock.String())

	indexPath := filepath.Join(outDir, "index.html")
	return os.WriteFile(indexPath, []byte(htmlContent), 0644)
}

// WriteVdir writes individual .ics files (one event per file) for vdir-based tools like khal.
func (g *Generator) WriteVdir(matches []tabt.MatchEntry, vdirPath string) (int, error) {
	if err := os.MkdirAll(vdirPath, 0755); err != nil {
		return 0, fmt.Errorf("failed to create vdir directory %s: %w", vdirPath, err)
	}

	count := 0
	for _, m := range matches {
		if IsByeMatch(m) {
			continue
		}
		events := g.GenerateEvents([]tabt.MatchEntry{m})
		if len(events) == 0 {
			continue
		}

		uid := m.MatchUniqueId
		if uid == "" {
			uid = m.MatchId
		}
		filename := fmt.Sprintf("%s.ics", strings.ReplaceAll(uid, "/", "-"))
		filePath := filepath.Join(vdirPath, filename)

		content := BuildCalendarString(g.ClubName, events)
		if err := os.WriteFile(filePath, []byte(content), 0644); err != nil {
			return count, fmt.Errorf("failed to write %s: %w", filePath, err)
		}
		count++
	}
	return count, nil
}


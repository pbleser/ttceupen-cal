package ical

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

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
	ClubCode      string
	ClubName      string
	Duration      time.Duration
	Timezone      *time.Location
	DivisionMap   map[int]tabt.TeamEntry // division ID -> TeamEntry
	TeamLetterMap map[string]tabt.TeamEntry
	CurrentTeams  []string // team letters active in current season
}

// NewGenerator creates an iCalendar generator.
func NewGenerator(clubCode, clubName string, currentTeams, allTeams []tabt.TeamEntry, duration time.Duration) (*Generator, error) {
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
		ClubCode:      clubCode,
		ClubName:      clubName,
		Duration:      duration,
		Timezone:      loc,
		DivisionMap:   divMap,
		TeamLetterMap: teamLetterMap,
		CurrentTeams:  curTeamLetters,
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

		homeTeam := g.CleanTeamName(m.HomeTeam, m.HomeClub)
		awayTeam := g.CleanTeamName(m.AwayTeam, m.AwayClub)

		// Title / Summary: "[2C] HomeTeam vs AwayTeam"
		summary := fmt.Sprintf("[%s] %s vs %s", shortDiv, homeTeam, awayTeam)

		isHome := strings.EqualFold(m.HomeClub, g.ClubCode)
		role := "Auswärtsspiel ✈️"
		if isHome {
			role = "Heimspiel 🏠"
		}

		// Location
		locStr := FormatLocation(m.VenueEntry)

		// Description
		var descLines []string
		descLines = append(descLines, fmt.Sprintf("%s (%s)", summary, role))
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
func (g *Generator) WriteCalendars(matches []tabt.MatchEntry, outDir string) (map[string]int, error) {
	if err := os.MkdirAll(outDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create output directory %s: %w", outDir, err)
	}

	teamMatches := make(map[string][]tabt.MatchEntry)
	var validMatches []tabt.MatchEntry

	for _, m := range matches {
		if IsByeMatch(m) {
			continue
		}
		validMatches = append(validMatches, m)
		letter := g.DetermineTeamLetter(m)
		if letter != "" {
			teamMatches[letter] = append(teamMatches[letter], m)
		}
	}

	results := make(map[string]int)

	// Sort team letters
	var letters []string
	for l := range teamMatches {
		letters = append(letters, l)
	}
	sort.Strings(letters)

	// Helper to sort matches chronologically
	sortChronological := func(ms []tabt.MatchEntry) {
		sort.SliceStable(ms, func(i, j int) bool {
			dtI := ms[i].Date + " " + ms[i].Time
			dtJ := ms[j].Date + " " + ms[j].Time
			return dtI < dtJ
		})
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
		results[filename] = len(events)
	}

	// Generate combined file
	sortChronological(validMatches)
	allEvents := g.GenerateEvents(validMatches)
	combinedTitle := fmt.Sprintf("%s - Alle Mannschaften", g.ClubName)
	combinedFilename := "ttc-eupen-all.ics"
	combinedPath := filepath.Join(outDir, combinedFilename)

	content := BuildCalendarString(combinedTitle, allEvents)
	if err := os.WriteFile(combinedPath, []byte(content), 0644); err != nil {
		return nil, fmt.Errorf("failed to write %s: %w", combinedPath, err)
	}
	results[combinedFilename] = len(allEvents)

	// Write logo into outDir
	if len(logoPNG) > 0 {
		_ = os.WriteFile(filepath.Join(outDir, "logo.png"), logoPNG, 0644)
	}

	// Generate index.html landing page for GitHub Pages
	_ = g.WriteIndexHTML(outDir, results)

	return results, nil
}

// WriteIndexHTML creates a modern, mobile-friendly landing page in outDir.
func (g *Generator) WriteIndexHTML(outDir string, results map[string]int) error {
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
          <h3>Mannschaft %s</h3>
        </div>
        <p class="div-name">%s</p>
        <p class="match-count">%d Spiele im Spielplan</p>
        <div class="actions">
          <a class="btn primary" href="webcal://pbleser.github.io/ttceupen-cal/%s">Abonnieren (iPhone / Mac / Outlook)</a>
          <a class="btn secondary" href="https://calendar.google.com/calendar/render?cid=https%%3A%%2F%%2Fpbleser.github.io%%2Fttceupen-cal%%2F%s" target="_blank" rel="noopener">Google Kalender</a>
          <a class="btn text" href="%s" download>Kalenderdatei (.ics) herunterladen</a>
        </div>
      </div>`,
			shortDiv, letter, tEntry.DivisionName, count, filename, filename, filename))
	}

	allCount := results["ttc-eupen-all.ics"]

	html := fmt.Sprintf(`<!DOCTYPE html>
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
    .container { max-width: 900px; margin: 0 auto; }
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
      transition: background 0.15s ease;
    }
    .btn.primary { background: var(--primary); color: #fff; }
    .btn.primary:hover { background: var(--primary-hover); }
    .btn.secondary { background: var(--border); color: var(--text); }
    .btn.secondary:hover { opacity: 0.85; }
    .btn.text { color: var(--text-muted); font-size: 0.85rem; }
    .btn.text:hover { color: var(--text); }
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
      <p class="subtitle">Abonniere die offiziellen Spielpläne direkt in deinem Smartphone-Kalender</p>
    </header>

    <div class="card all-teams" style="margin-bottom: 1.5rem;">
      <div class="card-header">
        <span class="badge">GESAMTER VEREIN</span>
        <h3>Alle Mannschaften (A bis E)</h3>
      </div>
      <p class="div-name">Alle Meisterschaftsspiele aller Eupener Mannschaften in einem Kalender</p>
      <p class="match-count">%d Spiele im Spielplan</p>
      <div class="actions" style="flex-direction: row; flex-wrap: wrap;">
        <a class="btn primary" style="flex: 1;" href="webcal://pbleser.github.io/ttceupen-cal/ttc-eupen-all.ics">Abonnieren (iPhone / Mac / Outlook)</a>
        <a class="btn secondary" style="flex: 1;" href="https://calendar.google.com/calendar/render?cid=https%%3A%%2F%%2Fpbleser.github.io%%2Fttceupen-cal%%2Fttc-eupen-all.ics" target="_blank" rel="noopener">Google Kalender</a>
        <a class="btn text" href="ttc-eupen-all.ics" download>Kalenderdatei (.ics) herunterladen</a>
      </div>
    </div>

    <div class="grid">
      %s
    </div>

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
</body>
</html>`, g.ClubName, g.ClubCode, g.ClubName, g.ClubCode, allCount, teamCards.String())

	indexPath := filepath.Join(outDir, "index.html")
	return os.WriteFile(indexPath, []byte(html), 0644)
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


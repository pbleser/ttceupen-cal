package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"ttcal/ical"
	"ttcal/routing"
	"ttcal/tabt"
)

func main() {
	clubFlag := flag.String("club", "L272", "Club code (e.g. L272 for TTC Eupen)")
	seasonFlag := flag.Int("season", 0, "Season ID (0 for current season)")
	outDirFlag := flag.String("out", "./calendars", "Output directory for .ics files")
	durationFlag := flag.String("duration", "5h", "Estimated match duration (e.g. 5h, 4h)")
	includePrevFlag := flag.Bool("include-previous", true, "Include matches from 1 previous season for rolling history")
	vdirFlag := flag.String("vdir", "", "Optional directory to output 1-event-per-file format for vdir/khal")
	endpointFlag := flag.String("endpoint", "https://api.aftt.be/0.7/", "TabT SOAP API endpoint")
	insecureFlag := flag.Bool("insecure", false, "Skip TLS certificate verification")
	tomtomKeyFlag := flag.String("tomtom-key", os.Getenv("TOMTOM_API_KEY"), "TomTom API Key for traffic and routing")

	flag.Parse()

	duration, err := time.ParseDuration(*durationFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error parsing -duration: %v\n", err)
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	fmt.Printf("Connecting to TabT API at %s...\n", *endpointFlag)
	client, err := tabt.NewClient(tabt.ClientOptions{
		Endpoint:    *endpointFlag,
		InsecureTLS: *insecureFlag,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error initializing client: %v\n", err)
		os.Exit(1)
	}

	// Fetch seasons list to find season names
	seasonsResp, err := client.GetSeasons(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to retrieve seasons list: %v\n", err)
		os.Exit(1)
	}

	seasonMap := make(map[int]string)
	for _, s := range seasonsResp.SeasonEntries {
		seasonMap[s.Season] = s.Name
	}

	// Determine season
	season := *seasonFlag
	seasonName := ""
	if season == 0 {
		season = seasonsResp.CurrentSeason
		seasonName = seasonsResp.CurrentSeasonName
		fmt.Printf("Using current season %d (%s)\n", season, seasonName)
	} else {
		seasonName = seasonMap[season]
		if seasonName == "" {
			seasonName = fmt.Sprintf("Saison %d", season)
		}
		fmt.Printf("Using requested season %d (%s)\n", season, seasonName)
	}

	// Retrieve club teams
	fmt.Printf("Retrieving teams for club %s...\n", *clubFlag)
	teamsResp, err := client.GetClubTeams(ctx, *clubFlag, season)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to retrieve club teams: %v\n", err)
		os.Exit(1)
	}

	clubName := teamsResp.ClubName
	if clubName == "TT Eupen" || clubName == "" {
		clubName = "TTC Eupen"
	}
	fmt.Printf("Found club: %s (%s) with %d teams:\n", clubName, *clubFlag, len(teamsResp.TeamEntries))
	for _, t := range teamsResp.TeamEntries {
		fmt.Printf("  • Team %s: %s (Div ID: %d)\n", t.Team, t.DivisionName, t.DivisionId)
	}

	// Retrieve matches for current season
	fmt.Printf("\nRetrieving matches for club %s (season %d)...\n", *clubFlag, season)
	matchesResp, err := client.GetMatches(ctx, *clubFlag, "", season)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to retrieve matches: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Retrieved %d match entries for season %d.\n", matchesResp.MatchCount, season)

	curMatches := matchesResp.TeamMatchesEntries
	var prevMatches []tabt.MatchEntry
	currentTeams := teamsResp.TeamEntries
	allTeams := append([]tabt.TeamEntry{}, teamsResp.TeamEntries...)
	prevSeasonName := ""

	// Include exactly 1 previous season if enabled
	if *includePrevFlag && season > 1 {
		prevSeason := season - 1
		prevSeasonName = seasonMap[prevSeason]
		fmt.Printf("\nRetrieving previous season %d (%s) for rolling history...\n", prevSeason, prevSeasonName)
		prevTeamsResp, err := client.GetClubTeams(ctx, *clubFlag, prevSeason)
		if err != nil {
			fmt.Printf("Notice: could not retrieve teams for previous season %d: %v\n", prevSeason, err)
		} else {
			allTeams = append(allTeams, prevTeamsResp.TeamEntries...)
		}

		prevMatchesResp, err := client.GetMatches(ctx, *clubFlag, "", prevSeason)
		if err != nil {
			fmt.Printf("Notice: could not retrieve matches for previous season %d: %v\n", prevSeason, err)
		} else {
			prevMatches = prevMatchesResp.TeamMatchesEntries
			fmt.Printf("Added %d matches from previous season %d.\n", len(prevMatches), prevSeason)
		}
	}

	// Summer transition guard: if new season has no teams yet, fallback to previous season's teams
	if len(currentTeams) == 0 && len(allTeams) > 0 {
		currentTeams = allTeams
	}

	// Initialize router with TomTom key (or fallback) and venue cache
	router := routing.NewRouter(*tomtomKeyFlag, filepath.Join("assets", "venues_cache.json"))

	// Create generator
	gen, err := ical.NewGenerator(*clubFlag, clubName, seasonName, prevSeasonName, currentTeams, allTeams, duration, router)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error creating ical generator: %v\n", err)
		os.Exit(1)
	}

	// Generate and write calendars
	absOutDir, err := filepath.Abs(*outDirFlag)
	if err != nil {
		absOutDir = *outDirFlag
	}
	fmt.Printf("\nGenerating iCalendar (.ics) files into %s...\n", absOutDir)

	results, err := gen.WriteCalendars(curMatches, prevMatches, absOutDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to write calendars: %v\n", err)
		os.Exit(1)
	}

	// Display results sorted by filename
	var filenames []string
	for fn := range results {
		filenames = append(filenames, fn)
	}
	sort.Strings(filenames)

	fmt.Println("\nSuccessfully generated calendars:")
	for _, fn := range filenames {
		fmt.Printf("  ✓ %-20s (%d scheduled matches in current season)\n", fn, results[fn])
	}

	if *vdirFlag != "" {
		absVdir, err := filepath.Abs(*vdirFlag)
		if err != nil {
			absVdir = *vdirFlag
		}
		combined := append(append([]tabt.MatchEntry{}, curMatches...), prevMatches...)
		vCount, err := gen.WriteVdir(combined, absVdir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to write vdir: %v\n", err)
		} else {
			fmt.Printf("  ✓ vdir directory:    %s (%d individual event files)\n", absVdir, vCount)
		}
	}

	fmt.Println("\nDone! You can import these .ics files into Apple Calendar, Google Calendar, Outlook, or your phone.")
}

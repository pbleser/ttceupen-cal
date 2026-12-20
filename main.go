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
	"ttcal/tabt"
)

func main() {
	clubFlag := flag.String("club", "L272", "Club code (e.g. L272 for TTC Eupen)")
	seasonFlag := flag.Int("season", 0, "Season ID (0 for current season)")
	outDirFlag := flag.String("out", "./calendars", "Output directory for .ics files")
	durationFlag := flag.String("duration", "4h", "Estimated match duration (e.g. 4h, 3h30m)")
	includePrevFlag := flag.Bool("include-previous", true, "Include matches from 1 previous season for rolling history")
	vdirFlag := flag.String("vdir", "", "Optional directory to output 1-event-per-file format for vdir/khal")
	endpointFlag := flag.String("endpoint", "https://api.aftt.be/0.7/", "TabT SOAP API endpoint")
	insecureFlag := flag.Bool("insecure", false, "Skip TLS certificate verification")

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

	// Determine season
	season := *seasonFlag
	seasonName := ""
	if season == 0 {
		fmt.Println("Retrieving current season...")
		curSeason, curSeasonName, err := client.GetCurrentSeason(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to get current season: %v\n", err)
			os.Exit(1)
		}
		season = curSeason
		seasonName = curSeasonName
		fmt.Printf("Using current season %d (%s)\n", season, seasonName)
	} else {
		fmt.Printf("Using requested season %d\n", season)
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

	currentTeams := teamsResp.TeamEntries
	allTeams := append([]tabt.TeamEntry{}, teamsResp.TeamEntries...)
	allMatches := append([]tabt.MatchEntry{}, matchesResp.TeamMatchesEntries...)

	// Include exactly 1 previous season if enabled
	if *includePrevFlag && season > 1 {
		prevSeason := season - 1
		fmt.Printf("\nRetrieving previous season %d for rolling history...\n", prevSeason)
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
			allMatches = append(allMatches, prevMatchesResp.TeamMatchesEntries...)
			fmt.Printf("Added %d matches from previous season %d.\n", len(prevMatchesResp.TeamMatchesEntries), prevSeason)
		}
	}

	// Summer transition guard: if new season has no teams yet, fallback to previous season's teams
	if len(currentTeams) == 0 && len(allTeams) > 0 {
		currentTeams = allTeams
	}

	// Deduplicate matches by unique ID
	var combinedMatches []tabt.MatchEntry
	seenMatch := make(map[string]bool)
	for _, m := range allMatches {
		uid := m.MatchUniqueId
		if uid == "" {
			uid = m.MatchId
		}
		if uid != "" {
			if seenMatch[uid] {
				continue
			}
			seenMatch[uid] = true
		}
		combinedMatches = append(combinedMatches, m)
	}

	// Create generator
	gen, err := ical.NewGenerator(*clubFlag, clubName, currentTeams, allTeams, duration)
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

	results, err := gen.WriteCalendars(combinedMatches, absOutDir)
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
		fmt.Printf("  ✓ %-20s (%d scheduled matches)\n", fn, results[fn])
	}

	if *vdirFlag != "" {
		absVdir, err := filepath.Abs(*vdirFlag)
		if err != nil {
			absVdir = *vdirFlag
		}
		vCount, err := gen.WriteVdir(combinedMatches, absVdir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to write vdir: %v\n", err)
		} else {
			fmt.Printf("  ✓ vdir directory:    %s (%d individual event files)\n", absVdir, vCount)
		}
	}

	fmt.Println("\nDone! You can import these .ics files into Apple Calendar, Google Calendar, Outlook, or your phone.")
}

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

	// Retrieve matches for the club
	fmt.Printf("\nRetrieving matches for club %s...\n", *clubFlag)
	matchesResp, err := client.GetMatches(ctx, *clubFlag, "", season)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to retrieve matches: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Retrieved %d total match entries.\n", matchesResp.MatchCount)

	// Create generator
	gen, err := ical.NewGenerator(*clubFlag, clubName, teamsResp.TeamEntries, duration)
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

	results, err := gen.WriteCalendars(matchesResp.TeamMatchesEntries, absOutDir)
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
		vCount, err := gen.WriteVdir(matchesResp.TeamMatchesEntries, absVdir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to write vdir: %v\n", err)
		} else {
			fmt.Printf("  ✓ vdir directory:    %s (%d individual event files)\n", absVdir, vCount)
		}
	}

	fmt.Println("\nDone! You can import these .ics files into Apple Calendar, Google Calendar, Outlook, or your phone.")
}

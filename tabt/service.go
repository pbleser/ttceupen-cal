package tabt

import (
	"context"
	"fmt"
)

// GetSeasons retrieves the list of available seasons.
func (c *Client) GetSeasons(ctx context.Context) (*GetSeasonsResponse, error) {
	req := GetSeasonsRequest{}
	var resp GetSeasonsResponse
	if err := c.Call(ctx, "GetSeasons", req, &resp); err != nil {
		return nil, fmt.Errorf("GetSeasons failed: %w", err)
	}
	return &resp, nil
}

// GetCurrentSeason returns the current season ID and season name.
func (c *Client) GetCurrentSeason(ctx context.Context) (int, string, error) {
	resp, err := c.GetSeasons(ctx)
	if err != nil {
		return 0, "", err
	}
	return resp.CurrentSeason, resp.CurrentSeasonName, nil
}

// GetClubTeams retrieves all teams for a given club (e.g. "L272").
func (c *Client) GetClubTeams(ctx context.Context, club string, season int) (*GetClubTeamsResponse, error) {
	req := GetClubTeamsRequest{
		Club:   club,
		Season: season,
	}
	var resp GetClubTeamsResponse
	if err := c.Call(ctx, "GetClubTeams", req, &resp); err != nil {
		return nil, fmt.Errorf("GetClubTeams failed for club %s: %w", club, err)
	}
	return &resp, nil
}

// GetMatches retrieves matches for a club, optionally filtered by team.
func (c *Client) GetMatches(ctx context.Context, club, team string, season int) (*GetMatchesResponse, error) {
	req := GetMatchesRequest{
		Club:             club,
		Team:             team,
		Season:           season,
		WithDetails:      1,
		ShowDivisionName: "yes",
	}
	var resp GetMatchesResponse
	if err := c.Call(ctx, "GetMatches", req, &resp); err != nil {
		return nil, fmt.Errorf("GetMatches failed for club %s team %s: %w", club, team, err)
	}
	return &resp, nil
}

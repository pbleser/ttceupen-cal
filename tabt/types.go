package tabt

import "encoding/xml"

// SOAP Envelope wrappers

type soapEnvelopeRequest struct {
	XMLName xml.Name `xml:"soapenv:Envelope"`
	SoapEnv string   `xml:"xmlns:soapenv,attr"`
	Tab     string   `xml:"xmlns:tab,attr"`
	Header  string   `xml:"soapenv:Header"`
	Body    soapBodyRequest
}

type soapBodyRequest struct {
	XMLName xml.Name    `xml:"soapenv:Body"`
	Payload interface{} `xml:",any"`
}

type soapEnvelopeResponse struct {
	XMLName xml.Name         `xml:"Envelope"`
	Body    soapBodyResponse `xml:"Body"`
}

type soapBodyResponse struct {
	XMLName xml.Name `xml:"Body"`
	Content []byte   `xml:",innerxml"`
}

// Request types

type GetSeasonsRequest struct {
	XMLName xml.Name `xml:"tab:GetSeasonsRequest"`
}

type GetClubTeamsRequest struct {
	XMLName xml.Name `xml:"tab:GetClubTeamsRequest"`
	Club    string   `xml:"tab:Club"`
	Season  int      `xml:"tab:Season,omitempty"`
}

type GetMatchesRequest struct {
	XMLName              xml.Name `xml:"tab:GetMatchesRequest"`
	Club                 string   `xml:"tab:Club,omitempty"`
	Team                 string   `xml:"tab:Team,omitempty"`
	DivisionId           int      `xml:"tab:DivisionId,omitempty"`
	Season               int      `xml:"tab:Season,omitempty"`
	WithDetails          int      `xml:"tab:WithDetails,omitempty"`
	ShowDivisionName     string   `xml:"tab:ShowDivisionName,omitempty"`
}

// Response types

type SeasonEntry struct {
	Season    int    `xml:"Season"`
	Name      string `xml:"Name"`
	IsCurrent bool   `xml:"IsCurrent"`
}

type GetSeasonsResponse struct {
	XMLName           xml.Name      `xml:"GetSeasonsResponse"`
	CurrentSeason     int           `xml:"CurrentSeason"`
	CurrentSeasonName string        `xml:"CurrentSeasonName"`
	SeasonEntries     []SeasonEntry `xml:"SeasonEntries"`
}

type TeamEntry struct {
	TeamId           string `xml:"TeamId"`
	Team             string `xml:"Team"`
	DivisionId       int    `xml:"DivisionId"`
	DivisionName     string `xml:"DivisionName"`
	DivisionCategory int    `xml:"DivisionCategory"`
	MatchType        int    `xml:"MatchType"`
}

type GetClubTeamsResponse struct {
	XMLName     xml.Name    `xml:"GetClubTeamsResponse"`
	ClubName    string      `xml:"ClubName"`
	TeamCount   int         `xml:"TeamCount"`
	TeamEntries []TeamEntry `xml:"TeamEntries"`
}

type VenueEntry struct {
	Name    string `xml:"Name"`
	Street  string `xml:"Street"`
	Town    string `xml:"Town"`
	Phone   string `xml:"Phone"`
	Comment string `xml:"Comment"`
}

type MatchEntry struct {
	MatchId          string      `xml:"MatchId"`
	WeekName         string      `xml:"WeekName"`
	Date             string      `xml:"Date"`
	Time             string      `xml:"Time"`
	Venue            string      `xml:"Venue"`
	VenueClub        string      `xml:"VenueClub"`
	VenueEntry       *VenueEntry `xml:"VenueEntry"`
	HomeClub         string      `xml:"HomeClub"`
	HomeTeam         string      `xml:"HomeTeam"`
	AwayClub         string      `xml:"AwayClub"`
	AwayTeam         string      `xml:"AwayTeam"`
	Score            string      `xml:"Score"`
	MatchUniqueId    string      `xml:"MatchUniqueId"`
	NextWeekName     string      `xml:"NextWeekName"`
	PreviousWeekName string      `xml:"PreviousWeekName"`
	IsHomeForfeited  bool        `xml:"IsHomeForfeited"`
	IsAwayForfeited  bool        `xml:"IsAwayForfeited"`
	DivisionId       int         `xml:"DivisionId"`
	DivisionCategory int         `xml:"DivisionCategory"`
	IsHomeWithdrawn  string      `xml:"IsHomeWithdrawn"`
	IsAwayWithdrawn  string      `xml:"IsAwayWithdrawn"`
	IsValidated      bool        `xml:"IsValidated"`
	IsLocked         bool        `xml:"IsLocked"`
}

type GetMatchesResponse struct {
	XMLName            xml.Name     `xml:"GetMatchesResponse"`
	MatchCount         int          `xml:"MatchCount"`
	TeamMatchesEntries []MatchEntry `xml:"TeamMatchesEntries"`
}

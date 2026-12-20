# TTC Eupen (L272) TabT Calendar Exporter (`ttcal`)

A Go tool that connects to the public FRBTT / TabT API to retrieve season calendars for table tennis teams of **TTC Eupen (L272)** and converts them into standard iCalendar (`.ics`) files suitable for import into Google Calendar, Apple Calendar, Outlook, and mobile phones.

## Features

- **TabT SOAP API Integration**: Automatically queries `GetSeasons`, `GetClubTeams`, and `GetMatches` against `api.aftt.be`.
- **TLS & Routing Handling**: Works seamlessly with AFTT's server infrastructure and SSL configuration.
- **RFC 5545 Compliant**: Includes `Europe/Brussels` VTIMEZONE definitions, line folding, UID management, and escaping.
- **Clean Event Summaries**: Formats event titles as `[<Division>] <Home> vs <Away>` (e.g., `[2C] Eupen A vs Oupeye A`).
- **Comprehensive Match Information**:
  - Exact date & time (4-hour duration per match)
  - Venue name and full address
  - Venue access notes (showers, entrances, hall notes)
  - Home 🏠 vs Away ✈️ indicator
  - Week/round number & Match ID
  - Match scores for completed games
- **Bye Round Filter**: Automatically excludes exempt "Bye" weeks.
- **Both Individual and Combined Calendars**:
  - `ttc-eupen-a.ics`
  - `ttc-eupen-b.ics`
  - `ttc-eupen-c.ics`
  - `ttc-eupen-d.ics`
  - `ttc-eupen-e.ics`
  - `ttc-eupen-all.ics` (all teams combined)

## Usage

### Run directly with `go run`

```bash
go run .
```

### Build binary

```bash
go build -o ttcal .
./ttcal
```

### CLI Flags

| Flag | Default | Description |
|---|---|---|
| `-club` | `L272` | Club code (default is TTC Eupen) |
| `-season` | `0` | Season ID (`0` automatically detects current season) |
| `-out` | `./calendars` | Output directory for `.ics` files |
| `-vdir` | `""` | Optional directory to write 1-event-per-file format for `khal`/`vdirsyncer` |
| `-duration` | `4h` | Estimated match duration (e.g. `4h`, `3h30m`) |
| `-endpoint` | `https://api.aftt.be/0.7/` | TabT API endpoint URL |
| `-insecure` | `false` | Skip TLS certificate verification |

Example generating both standard `.ics` files and a `vdir` folder for `khal`/`ikhal`:

```bash
./ttcal -vdir ./calendars-vdir
```

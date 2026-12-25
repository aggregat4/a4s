# RSSGrid

A simple, fast, and persistent personal dashboard for consuming text-based content from various web feeds.

## Requirements

- Go 1.21 or later
- SQLite 3
- An OIDC provider

## Installation

1. Clone the repository:
   ```bash
   git clone https://github.com/aggregat4/rssgrid.git
   cd rssgrid
   ```

2. Install dependencies:
   ```bash
   go mod download
   ```

3. Set up configuration:
   ```bash
   # Copy the example configuration file
   mkdir -p ~/.config/rssgrid
   cp config/rssgrid.json.example ~/.config/rssgrid/rssgrid.json
   
   # Edit the configuration file with your settings
   nano ~/.config/rssgrid/rssgrid.json
   ```

4. Build and run:
   ```bash
   go build -o rssgrid cmd/rssgrid/main.go
   ./rssgrid
   ```

## Configuration

RSSGrid uses a configuration file located at `~/.config/rssgrid/rssgrid.json` (or `$XDG_CONFIG_HOME/rssgrid/rssgrid.json` if set). You can also use environment variables for sensitive configuration.

### Configuration File

The file is plain JSON, without comments;
[`config/rssgrid.json.example`](config/rssgrid.json.example) has every setting.
To use another file, start RSSGrid with `-config <file>`.

| Setting | Meaning |
|---|---|
| `addr` | Address the server listens on |
| `db_path` | The SQLite database file |
| `update_interval` | Time between feed updates, such as `30m` or `1h` |
| `max_posts_per_feed` | How many posts to keep per feed; older ones are deleted |
| `session_key` | Encrypts the session cookie: at least 32 random bytes, for example from `openssl rand -base64 32`. The example's value is rejected. |
| `secure_cookies` | Send the session cookie over HTTPS only. Set it to `true` when serving over HTTPS. |
| `oidc` | The OpenID Provider, and RSSGrid's registration there |

### Environment Variables

For sensitive configuration, you can use environment variables instead of putting them in the config file:

- `RSSGRID_OIDC_ISSUER_URL`: The URL of your OIDC provider
- `RSSGRID_OIDC_CLIENT_ID`: Your OIDC client ID
- `RSSGRID_OIDC_CLIENT_SECRET`: Your OIDC client secret
- `RSSGRID_SESSION_KEY`: A secure key for session encryption (at least 32 bytes; the example placeholder value is rejected at startup)

Environment variables take precedence over values in the configuration file.

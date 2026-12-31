# Operations

## Server

Any Linux server with a public IPv4 works; 512 MB of memory is plenty. Name it after the mail host
(`mail.example.com`): most providers, DigitalOcean included, derive the reverse DNS (PTR) from the name,
and receiving servers compare it with the name lfr greets them with.

```sh
curl -fsSL https://lfr.email/install.sh | sudo sh
sudo lfr setup --hostname mail.example.com --acme-email you@example.com --systemd
```

Without sudo the script installs to `~/.local/bin`, which is enough on a machine that only drives a
server over ssh. `lfr setup --systemd` needs it in `/usr/local/bin`, because the service cannot see
home directories. The script warns when an older lfr comes first on PATH and would run instead.
As root it installs a binary owned by root.

The service runs as user `lfr`, may bind ports 25, 80 and 443, can write only `/var/lib/lfr`, and is
capped at 400 MB. Add the user your agent runs as to the `lfr` group to use the CLI without sudo:
`sudo usermod -aG lfr agent`. Logs: `journalctl -u lfr`.

Open ports 25, 80 and 443 in any firewall. Port 80 is needed for Let's Encrypt and redirects to HTTPS.

Measured on 2026-10-20: an idle server holds about 25 MB of memory (resident set size) with one domain
and one list.

**From a laptop.** The agent and the newsletter files usually live elsewhere. With ssh access as a
member of the `lfr` group, `LFR_REMOTE=user@server lfr <command>` (or `--remote`) runs every command
against the server: lfr starts `lfr proxy` over ssh and reuses the connection for a minute.

## HTTP client addresses behind a reverse proxy

Signup limits and signup and confirmation records use the visitor's IP. By default,
`web.trusted_proxies` is `127.0.0.0/8,::1` (loopback). The default also trusts lfr's built-in
Cloudflare edge ranges so direct Cloudflare connections keep working. With Caddy on the same
server, no lfr configuration is needed.

For **Cloudflare → Caddy → lfr**, keep the original host and limit which connections may supply
`CF-Connecting-IP`. Caddy forwards most incoming headers by default, so a visitor reaching
Caddy directly could otherwise supply a false address. Replace the Cloudflare ranges below with
the current [published ranges](https://www.cloudflare.com/ips/) when they change.

The example starts lfr with `lfr serve --http 127.0.0.1:8080 --https off` and trusts only Caddy:

```sh
lfr config web.trusted_proxies '127.0.0.1,::1'
```

```caddyfile
news.example.com {
	@cloudflare remote_ip 173.245.48.0/20 103.21.244.0/22 103.22.200.0/22 103.31.4.0/22 141.101.64.0/18 108.162.192.0/18 190.93.240.0/20 188.114.96.0/20 197.234.240.0/22 198.41.128.0/17 162.158.0.0/15 104.16.0.0/13 104.24.0.0/14 172.64.0.0/13 131.0.72.0/22 2400:cb00::/32 2606:4700::/32 2803:f800::/32 2405:b500::/32 2405:8100::/32 2a06:98c0::/29 2c0f:f248::/32
	handle @cloudflare {
		reverse_proxy 127.0.0.1:8080
	}
	handle {
		reverse_proxy 127.0.0.1:8080 {
			header_up -CF-Connecting-IP
			header_up X-Forwarded-For {remote_host}
		}
	}
}
```

lfr ignores both headers from untrusted peers. For trusted peers, `CF-Connecting-IP` takes
priority. If absent, lfr walks `X-Forwarded-For` from right to left until the first untrusted IP,
or uses the leftmost IP if all are trusted. Missing headers or an invalid address encountered
during this lookup give the peer's IP.

Changes apply immediately. An explicit comma-separated list of IPs or CIDRs replaces **all**
default trust, including Cloudflare, even if you enter the loopback list shown above.

```sh
lfr config web.trusted_proxies '127.0.0.1,::1,10.0.0.0/28'
lfr config web.trusted_proxies none   # ignore forwarding headers
lfr config web.trusted_proxies ''     # restore loopback and Cloudflare
```

## DNS

`lfr domain add example.com` prints every record: A and SPF for the mail host when it lives under the
domain, MX, SPF, two DKIM keys (RSA and Ed25519), DMARC, the MTA-STS policy record and host, TLS
reporting, plus an A record for each list website. Publish them with "DNS only" on Cloudflare: mail
records must not be proxied, and the mail host and `mta-sts.` host need their own certificates. List
websites (`news.example.com`) may be proxied once their certificate exists; set Cloudflare's SSL mode to
"Full (strict)".

- **DMARC** starts at `p=none` with reports to `dmarc-reports@<domain>`, which lfr reads itself
  (`lfr reports`). After a few weeks without failures, change it to `p=quarantine`.
- **DKIM** keys rotate in two steps. `lfr domain rotate <domain>` creates new keys that sign nothing
  yet and prints their records; publish them, and once `lfr domain dns <domain> --check` shows them,
  run `lfr domain rotate <domain>` again to switch. Keep the old records a week, then remove them.
- **MTA-STS** starts in `testing` mode: senders report TLS problems (`lfr reports`) but still deliver.
  After a few weeks of clean reports, `lfr config mta_sts.mode enforce`; the policy id changes with it,
  so update the `_mta-sts` record `lfr domain dns` prints.
- **Several domains** share the mail host: every domain's MX points at it.

Check with `lfr domain dns <domain> --check` and `lfr doctor`.

## Outbound delivery

**Direct** (no relay configured): lfr connects to each recipient's MX on port 25, uses STARTTLS when
offered and requires valid TLS where the domain publishes an enforcing MTA-STS policy. Needs outbound
port 25 and a clean, warmed-up IP with matching reverse DNS. `lfr relay` checks the port.

**Relay**: lfr builds and DKIM-signs every message itself and hands it over by authenticated SMTP. The
signature leaves out the fields relays rewrite (Date and Message-ID at SES, their own Feedback-ID), so
it survives the relay, and DMARC passes through its alignment whatever envelope the relay uses. The
relay's SPF mechanism (`--spf`) only matters when the relay sends with your domain in the envelope (a
custom MAIL FROM domain at SES, a return-path CNAME at SMTP2GO); it does no harm otherwise.

- **Amazon SES** (cheapest at volume): verify each domain in SES (it shows its own DKIM CNAMEs; add
  them), leave the sandbox, create SMTP credentials, then
  `lfr relay smtps://<SMTP user>@email-smtp.<region>.amazonaws.com:2465 --spf include:amazonses.com`.
  For bounces and complaints, create an SNS topic with an HTTPS subscription to the `ses` URL from
  `lfr relay`; lfr checks Amazon's signature on every message, confirms the subscription itself and
  from then on accepts only that topic. To move to another topic, `lfr config relay.sns_topic ""` first.
- **SMTP2GO** (free tier): add the sender domain, create an SMTP user, then
  `lfr relay smtp://<user>@mail.smtp2go.com:2525 --spf include:spf.smtp2go.com`, and add a webhook
  for bounces and spam complaints to the `smtp2go` URL from `lfr relay`. That URL is the only secret
  here, and lfr acts only on notifications about mail it sent to that address. Turn off the relay's own
  click and open tracking and unsubscribe footers; lfr handles those.

Rate: `lfr config relay.rate 14` matches SES's default sending quota per second.

## Deliverability checklist

1. `lfr doctor` shows no failures; reverse DNS matches the hostname.
2. Each list has `--address` (sender identity), and German lists an `--imprint-url`.
3. Start small: send the first issues to engaged readers, grow volume over weeks.
4. Register domains with Google Postmaster Tools and (for direct delivery) the IP with Microsoft SNDS.
5. Watch `lfr issue show` and `lfr events --kind complained --kind bounced`. A list pauses itself at
   0.3% complaints or 5% bounces; find the cause before `lfr list set <list> --resume`.

An operator pause (`lfr list set <list> --pause "reason"`) is a doctor warning and does not
change its exit code. Automatic bounce/complaint pauses remain failures. Both show the reason.
Existing pause origins are classified automatically on upgrade; new pauses record the origin explicitly.

## Spam filtering

New servers start with rules (authentication, blocklists, header and link anomalies, reputation).
Moving messages teaches the filter: `lfr mail mv <id> spam` for missed spam, `lfr mail mv <id> inbox` for
good mail in junk; replies count as good mail. After 20 of each, Bayes joins in. `lfr mail spam` shows
what it learned. Run `lfr mail spam --effective` to compare scoring, stored and prior weights and see which weights are capped.

Spamhaus refuses queries from large public resolvers. If the server's resolver is one of them, register
for a free Spamhaus DQS key and set `lfr config spam.dnsbl <key>.zen.dq.spamhaus.net,bl.spamcop.net`.

## Backups and upgrades

`lfr backup /var/backups/lfr-$(date +%F)` writes a consistent copy (database, messages, site templates)
into an empty directory while the server runs. The server streams it and the CLI writes and verifies
it, so the directory can be any path the caller can write; with `--remote user@host` it lands on your
machine. Restore only a backup that holds BACKUP-COMPLETE (written last): stop the service and copy the
directory back to `/var/lib/lfr` (owned by `lfr`). A backup leaves out empty folders (`sites/` without
custom sites, `msg/` without messages) and TLS certificates; lfr recreates the folders on start and
requests new certificates.

Upgrade: install the new binary (same command as installing), then `sudo systemctl restart lfr`.
Upgrade the CLI on every machine that runs `lfr backup` or `--remote` too: a CLI older than 0.2.2
cannot back up a 0.2.2 server and gets an error saying so.
Migrations run on start; there is no downgrade. From 0.2.2 on, lfr refuses a database written by a
newer version. Older binaries have no such guard: 0.2.1 and earlier open a newer database without a
word. That is harmless for 0.2.2's schema 2 (they ignore the list_texts table, so text overrides are
not applied), but it is not guaranteed for later schema changes.

## Troubleshooting

| Symptom | Look at |
| --- | --- |
| Mail is not arriving | `lfr domain dns <d> --check` (MX), port 25 open inbound, `journalctl -u lfr` |
| Messages stay queued | `lfr queue`: the last error says why; `lfr relay` |
| Mail lands in recipients' spam | `lfr doctor`, `lfr reports`, DMARC alignment, content (`lfr issue show`) |
| HTTPS certificate missing | DNS of the host points here, port 80 open, `lfr doctor` (tls lines) |
| A list stopped sending | `lfr list show <list>`: the pause reason |

## Privacy and data retention

Hourly housekeeping clears signup and confirmation IP addresses and the signup browser for
unsubscribed members after `retention.unsubscribed_days` (default 1095 days; configurable from 30 to
36500). The member row, status, dates, unsubscribe method and consent text stay, preserving
suppression and a minimal consent record. Unconfirmed signups are deleted after their confirmation
link expires.

`lfr reader forget` does not remove messages from that address in mailboxes, existing backups or
journald logs.

## Per-list reader texts

English and informal German are built in; other languages fall back to English. Use
`lfr list text <slug>` to see every effective text and its source. Overrides apply to confirmation
mail, signup and unsubscribe pages, consent, footers, archive labels and dates.

For formal German, for example:

```sh
lfr list text news confirm.subject 'Bitte bestätigen Sie Ihr Abonnement von %s'
lfr list text news confirm.subject --reset
lfr list text news --import nl.json
```

An import is a flat JSON object, such as
`{"confirm.subject":"Bevestig uw abonnement op %s","form.submit":"Aanmelden"}`. lfr checks the whole
file before it changes anything; an empty value resets its key and keys the file leaves out stay as
they are. Keep the English `%s` placeholders in order and write a literal percent sign as `%%`. `date`
is a Go layout such as `2-1-2006`; month names in a layout always print in English, so use digits for
other languages.

## Signup sources

Link to a list page with `?source=campaign-name`. The signup form copies that label into
a hidden `source` field without JavaScript; only `a-z`, `0-9`, `-` and `_` survive, at most
32 characters. POSTed labels get the same sanitization. Custom signup templates can use
`<input type="hidden" name="source" value="{{.Source}}">`.

`lfr list stats <list>` (also `--json`) groups membership records by source and shows signups
and currently confirmed readers. Web labels are stored as `web: campaign-name`; without a label,
the existing referrer or `web` fallback applies. Resubscriptions update the member's consent record,
so counts describe current records rather than a lifetime event total. Existing imported sources stay intact.
The source column already exists in schema 1: no source schema change or migration is needed.

## HTTPS behind HAProxy SNI passthrough

For a local HAProxy forwarding TLS unchanged, start lfr with
`lfr serve --https 127.0.0.1:8443 --https-proxy-protocol` and use `send-proxy-v2` on
HAProxy's backend server line (for example `server lfr 127.0.0.1:8443 send-proxy-v2`).
TLS still terminates in lfr; the binary PROXY v2 header precedes the TLS handshake.
Keep port 80 routed to lfr for ACME, and preserve any other flags in your service override.

The flag is off by default. When enabled, only transport peers exactly 127.0.0.1 or ::1
are accepted; all other connections are closed. Every connection must carry v2, with
TCP IPv4 or IPv6 addresses, or a LOCAL command (which retains the loopback peer).
Header reads have a five-second deadline and a 65,535-byte payload ceiling.
Rate limits, consent IPs and HTTP logs use the supplied source address. Trust every
local process accordingly; do not enable this on a directly accessed HTTPS listener.

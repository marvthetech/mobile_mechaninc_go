# Go live on Hostinger

This guide puts the site on a Hostinger VPS with HTTPS, email alerts and daily backups. Allow an hour or two, plus up to a day for the domain to start pointing at the server.

Replace `example.com` with your domain and `203.0.113.10` with your server's IP address wherever they appear. Hostinger sometimes renames its menus, so the labels may differ slightly.

**Contents:** [Before you start](#before-you-start) · [1 Server](#1-prepare-the-server) · [2 Domain](#2-point-the-domain-at-the-server) · [3 Firewall](#3-set-up-the-firewall) · [4 Install](#4-install-the-site) · [5 Settings](#5-fill-in-the-settings) · [6 Start](#6-start-the-site) · [7 Test](#7-test-it) · [8 Backups](#8-set-up-backups) · [Everyday tasks](#everyday-tasks) · [Problems](#if-something-goes-wrong)

## Before you start

You need:

- A Hostinger **VPS** plan, such as KVM 2. Shared web hosting cannot run this site.
- A domain name you control.
- Marvin's real phone number and email address.
- A mailbox that can send email, with its SMTP host, port, username and password.
- All open pull requests merged into `main` on GitHub.

## 1. Prepare the server

> **Warning:** changing the operating system erases everything on the server. If this VPS already runs another site or has files you need, stop here and get help adding this site alongside it.

On a new or empty VPS, open hPanel and go to **VPS → Manage → OS & Panel → Operating System**. Search for **Docker**, choose the **Ubuntu 24.04 with Docker** template, and set a strong root password.

Then connect from Terminal on your Mac:

```sh
ssh root@203.0.113.10
```

Update the server and check that Docker works:

```sh
apt-get update && apt-get -y upgrade && apt-get -y install git nano cron unattended-upgrades
docker compose version
```

Check that nothing else is using the web ports. This should print only a heading line:

```sh
ss -ltnp '( sport = :80 or sport = :443 )'
```

**Recommended:** sign in with an SSH key instead of a password, since servers are constantly probed for weak passwords. Hostinger can add a key in the VPS settings.

## 2. Point the domain at the server

In your domain's DNS settings (in hPanel, **Domains → DNS / Nameservers**), create these records and remove any other `A` records for the same names:

| Type | Name | Points to |
| --- | --- | --- |
| A | `@` | `203.0.113.10` |
| A | `www` | `203.0.113.10` |

Delete any `AAAA` records for `@` and `www`, unless they hold this server's IPv6 address. A wrong one stops HTTPS from working. If `www` is a `CNAME` pointing to `example.com`, you can leave it. Do not touch `MX` or `TXT` records, which your email uses.

Check from your Mac. Both lines should print your server's address before you go on to step 6:

```sh
dig +short example.com
dig +short www.example.com
```

## 3. Set up the firewall

In hPanel, open the VPS firewall settings. Allow the ports below, block everything else, and make sure the firewall is applied to this VPS.

| Port | Protocol | For |
| --- | --- | --- |
| 22 | TCP | Your SSH access. Leaving this out locks you out. |
| 80 | TCP | Issuing certificates and redirecting to HTTPS |
| 443 | TCP and UDP | The website |

The database and the app are never open to the internet.

## 4. Install the site

On the server:

```sh
git clone https://github.com/marvthetech/mobile_mechaninc_go.git /opt/repair
cd /opt/repair
```

Run all later commands from `/opt/repair`.

Create the settings file with new random database passwords. This stops if `.env` already exists, so it cannot overwrite one:

```sh
(umask 077; set -C
  {
    printf 'REPAIR_OWNER_PASSWORD=%s\n' "$(openssl rand -hex 32)"
    printf 'REPAIR_WEB_PASSWORD=%s\n' "$(openssl rand -hex 32)"
    sed '/^REPAIR_.*_PASSWORD=/d' .env.example
  } > .env
)
```

Never change these two passwords later by editing the file. The database keeps the originals and the site would stop working.

## 5. Fill in the settings

```sh
nano .env
```

Set these lines. Remove the `#` from the start of the last two. Save with Ctrl+O and Return, then exit with Ctrl+X.

```sh
BUSINESS_PHONE='(919) 555-0123'
BUSINESS_EMAIL=marvin@example.com
NOTIFICATIONS=email
NOTIFY_EMAIL=
SMTP_HOST=smtp.hostinger.com
SMTP_PORT=465
SMTP_USERNAME=marvin@example.com
SMTP_PASSWORD='the mailbox password'
SMTP_FROM=marvin@example.com
SITE_DOMAIN=example.com
COMPOSE_FILE=compose.yaml:compose.production.yaml
```

- The SMTP host and port shown are for a Hostinger mailbox. Other providers list theirs in their help pages, and many need an app password.
- `SMTP_FROM` usually has to be the same address as `SMTP_USERNAME`.
- Leave `NOTIFY_EMAIL` blank to send alerts to `BUSINESS_EMAIL`.
- Keep the single quotes around the phone number and the password.
- Keep a copy of `.env` in a password manager. Never put it on GitHub.

## 6. Start the site

```sh
docker compose up --build -d
docker compose ps -a
```

`db`, `web` and `caddy` should say **Up**. `migrate` should say **Exited (0)**, which means it finished its job. The HTTPS certificate usually arrives within a minute.

## 7. Test it

Do not announce the site until every line passes.

- [ ] `https://example.com` opens with no security warning.
- [ ] `http://example.com` and `https://www.example.com` both switch to `https://example.com`.
- [ ] The phone number and email in the footer are the real ones. Tap both on a phone.
- [ ] A test request from a phone, using mobile data, shows a reference number.
- [ ] The alert email arrives. Check spam too, and mark it "not spam" if it is there.
- [ ] Replying to the alert addresses the customer.
- [ ] After `reboot`, the site is back within a couple of minutes.

If the email does not arrive, see [Problems](#if-something-goes-wrong). The request is saved either way.

Then remove your test request, using the reference number from the page:

```sh
docker compose exec db psql -U repair_owner -d raleigh_repair -c "DELETE FROM repair_requests WHERE id = 'PASTE-REFERENCE-HERE'"
```

## 8. Set up backups

Make a backup, then prove it can be restored:

```sh
./deploy/backup.sh
./deploy/check-backup.sh
```

The second command should end with the number of saved requests. It uses a temporary database and never touches live data.

Run the backup every night at 3:17, server time. Run this once:

```sh
(crontab -l 2>/dev/null; echo '17 3 * * * /opt/repair/deploy/backup.sh >> /root/repair-backups/backup.log 2>&1') | crontab -
```

The next day, check that it ran:

```sh
ls -l /root/repair-backups
```

Backups are kept for 14 days. **They are on the same server, so they do not protect you if the server is lost.** Copy them somewhere else at least weekly. From your Mac:

```sh
mkdir -p ~/repair-backups
scp 'root@203.0.113.10:/root/repair-backups/*.dump' ~/repair-backups/
```

These files contain customer names, emails and phone numbers, so keep them private. Hostinger also makes its own weekly backups of the whole server, which are a useful second layer. Check hPanel for how long yours are kept.

## Everyday tasks

**See recent requests**

```sh
docker compose exec db psql -U repair_owner -d raleigh_repair -c "SELECT created_at, service_code, full_name, phone, email, vehicle, city, details FROM repair_requests ORDER BY created_at DESC LIMIT 20"
```

**Find requests whose alert was not sent.** Check this weekly at first. No rows means all is well.

```sh
docker compose exec db psql -U repair_owner -d raleigh_repair -c "SELECT id, created_at, notify_attempts FROM repair_requests WHERE notified_at IS NULL"
```

**Change a setting.** Edit `.env`, then:

```sh
docker compose up -d
```

**Update the site** after merging changes on GitHub. The site is briefly unavailable while it restarts.

```sh
./deploy/backup.sh
git log -1 --format=%h
git pull --ff-only
docker compose pull caddy
docker compose up --build -d
docker compose ps -a
```

**Undo an update.** Use the code that `git log` printed above. Your data is kept.

```sh
git checkout PASTE-CODE-HERE
docker compose up --build -d
```

Before the next update, return to the latest version with `git checkout main`.

**Restore a backup.** This replaces all current requests with those in the backup, so make a fresh backup first.

```sh
./deploy/backup.sh
docker compose stop web
docker compose exec -T db pg_restore -U repair_owner -d raleigh_repair --clean --if-exists --single-transaction < /root/repair-backups/FILE-NAME.dump
docker compose up -d
```

**Know when the site is down.** Point any free uptime monitor at `https://example.com/healthz`. It shows that the site is responding, but does not test the database or email.

**Keep the server updated.** About once a month, run `apt-get update && apt-get -y upgrade`, then `reboot`.

> **Never run `docker compose down -v`.** The `-v` deletes the database and every request in it.

## If something goes wrong

Start with the logs:

```sh
docker compose ps -a
docker compose logs --tail=80 web caddy migrate db
```

| What you see | Likely cause and fix |
| --- | --- |
| `required variable ... is missing a value` | That line in `.env` is blank or missing. |
| `Configuration error` in the `web` logs | The message names the setting to fix in `.env`. Then run `docker compose up -d`. |
| Browser cannot connect, or a certificate warning | The domain does not point here yet (step 2), or ports 80 and 443 are closed (step 3). After fixing it, run `docker compose restart caddy`. |
| `address already in use` in the `caddy` logs | Another web server is on ports 80 or 443. Find it with the `ss` command in step 1. |
| `502` error page | The `web` container is not running. Check its logs. |
| `Notification failed` with `535` or `authentication` | Wrong SMTP username or password, or the provider needs an app password. |
| `Notification failed` with `timeout` or `connection refused` | Wrong SMTP host or port, or a firewall is blocking it. |
| `password authentication failed` for the database | The `REPAIR_*` passwords in `.env` changed. Put the originals back. |

Failed alerts are retried automatically for as long as it takes, so once the settings are fixed the waiting emails go out, within an hour at most.

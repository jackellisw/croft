<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/logo-dark.svg">
  <img src="assets/logo-light.svg" alt="Croft" height="96">
</picture>

### Your home media server, set up and looked after

Croft builds the whole stack, connects every app, and tells you what broke when a film won't play.

[![Licence: Apache 2.0](https://img.shields.io/badge/licence-Apache_2.0-3d86bd)](LICENSE) ![Platform: Linux](https://img.shields.io/badge/platform-Linux-3d86bd) ![Status: pre-release](https://img.shields.io/badge/status-pre--release-e0a040)

[Features](#features) · [Get started](#get-started) · [Apps](#apps) · [Safety](#safety) · [Docs](#documentation) · [Contributing](#contributing)

<br>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/home-dark.png">
  <img src="docs/images/home-light.png" alt="Croft's Home page. It says that streamed films won't play because rclone stopped, and offers to fix it." width="900">
</picture>

</div>

> [!WARNING]
> Croft is a pre-release. There is nothing to download yet, so you build it yourself. Some apps are still drafts. [What was tested](docs/tested.md) lists every one.

## Features

- **Set up a server from one page.** Choose what you want to watch, read or hear. Croft installs the apps and connects them.
- **See the real cause.** One dead mount is one problem, not nine red apps.
- **Fix it from the page.** Croft shows each step first, and asks for your password.
- **Update with a way back.** Croft copies an app's data, updates it, and checks it. If something broke, it puts the old version back.
- **Follow a request.** See where a film, show, album or book got stuck on its way to your screen.
- **Try another media server.** Run Plex or Emby next to Jellyfin, with the same library.
- **Bring your own AI agent.** It can look at your stack over MCP. It can't change anything.

<table>
  <tr>
    <td width="50%" align="center">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/images/setup-dark.png">
        <img src="docs/images/setup-light.png" alt="A step of the setup that asks how good films should look.">
      </picture>
      <br><b>Set up a server</b>
    </td>
    <td width="50%" align="center">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/images/requests-dark.png">
        <img src="docs/images/requests-light.png" alt="The Requests page, which shows where each title got stuck.">
      </picture>
      <br><b>Follow a request</b>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/images/fix-dark.png">
        <img src="docs/images/fix-light.png" alt="A fix that waits for a password, with its three steps.">
      </picture>
      <br><b>Fix a problem</b>
    </td>
    <td width="50%" align="center">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/images/activity-dark.png">
        <img src="docs/images/activity-light.png" alt="The Activity page, with every step of an update and a button to undo it.">
      </picture>
      <br><b>Undo a change</b>
    </td>
  </tr>
</table>

## Get started

You need:

- Linux with Docker and Docker Compose, and a user who can run `docker ps`
- [Go](https://go.dev/dl/) 1.27 and [Node.js](https://nodejs.org) 26, to build it

**1. Build Croft**

```sh
git clone https://github.com/jackellisw/croft.git
cd croft/web
npm ci
npm run build
cd ..
go build -o croft ./cmd/croft
```

**2. Start it**

```sh
./croft serve
```

**3. Open <http://localhost:4747>**

Set up a new server, or choose the stack that you already have.

<details>
<summary><b>Open Croft from another device at home</b></summary>
<br>

By default, only the server itself can open the page. This turns on access from your home network, with a sign-in:

```sh
./croft access on
```

The connection isn't encrypted, so use it only on a network that you trust. Never forward a port to Croft. From outside your home, use an SSH tunnel:

```sh
ssh -L 4747:localhost:4747 YOUR_SERVER
```

</details>

## Apps

| Job | Tested with the real app | Draft |
|---|---|---|
| **Watch** | Jellyfin, Plex, Emby | Silo |
| **Request** | Seerr | Pulsarr |
| **Films and TV** | Radarr, Sonarr, Bazarr | |
| **Adult videos** | | Whisparr |
| **Music** | Lidarr, Navidrome | |
| **Books and comics** | Bindery, LazyLibrarian | Audiobookshelf, Kavita, Komga, Calibre-Web, Calibre-Web Automated, Chaptarr, BookOrbit, Grimmory |
| **Search** | Prowlarr, Byparr | Comet, StremThru, AIOStreams |
| **Usenet** | SABnzbd, InfiniDysk | AltMount |
| **Torrents** | qBittorrent, Gluetun, Decypharr | Zurg |
| **Helpers** | Tautulli | Profilarr, Cleanuparr, Maintainerr, NeutArr, WatchState |
| **Server** | rclone, Traefik, PostgreSQL | Authelia, cloudflared, pgAdmin, Traefik Proxy Admin |
| **Find and stream by themselves** | | Riven, Clyde, mediastorm |

"Tested" means that Croft passed its tests with the real app, last on 22 December 2026. The code has changed since, and paid accounts haven't been tested. [What was tested](docs/tested.md) has the details.

Is your app missing? [An app is one YAML file](docs/packs.md).

## Safety

- **Croft is never in the way.** Delete it, and your apps keep running.
- **Nothing changes without your password.** You see the exact commands first.
- **You can go back.** If Croft can't undo a step, it says so before you start.
- **It doesn't guess.** What Croft didn't check says "Not checked", never "Working".
- **It stays at home.** Croft has no telemetry and needs no Croft account.

Croft controls Docker, and whoever controls Docker controls the machine. [SECURITY.md](SECURITY.md) says what Croft can and can't protect you from.

## Command line

The page is optional. These are the commands you need most:

| Command | What it does |
|---|---|
| `croft check` | Checks the stack and names what broke |
| `croft trace "A Film (1999)"` | Shows where a title got stuck |
| `croft fix` | Fixes a problem, after your password |
| `croft update` | Lists updates, or updates one app |
| `croft undo` | Takes back the last change |
| `croft setup croft.yaml` | Builds a stack from a [short file](docs/decisions/0010-how-a-new-stack-is-laid-out.md) |

Run `croft help` for the rest.

### AI agents

Add this command to any agent that supports MCP:

```sh
/path/to/croft mcp
```

The agent can read the health of your stack, follow a title, and read logs. Croft hides the keys and passwords that it recognises. Don't give an agent your Croft password.

## Documentation

- [What was tested](docs/tested.md): every app and feature, and what is still a draft
- [The pack format](docs/packs.md): how to teach Croft a new app
- [The plan](docs/plan.md): where Croft is going
- [Decisions](docs/decisions/): why Croft works the way it does
- [Releasing](docs/releasing.md): how releases are built and signed

## Contributing

Bug reports, new apps and fixes are welcome. [CONTRIBUTING.md](CONTRIBUTING.md) explains how to build Croft, run the tests and send a change.

Found a security problem? Please [report it privately](SECURITY.md).

## Licence

Croft is under the [Apache License 2.0](LICENSE).

Croft supplies no films, shows, music or books. You bring your own accounts.

The names and logos of the apps belong to their owners, who don't make or endorse Croft. See [NOTICE](NOTICE).

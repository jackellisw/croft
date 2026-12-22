<img src="assets/icon.svg" width="64" height="64" alt="">

# Croft

Croft looks after the apps in a home media stack. It shows whether a request can get all the way to playback. When something breaks, it names the cause.

Croft is at an early stage, and there is no release to download. [How a release is made](docs/releasing.md) is ready for the first one. It can look at a stack, fix some problems, update apps, and build a new stack. The branch `milestone-1` holds a version that can only look. Read [the plan](docs/plan.md) and [the decisions](docs/decisions/) to see where it's going.

## What it knows

Sonarr, Radarr, Lidarr, Navidrome, Prowlarr, Bazarr, Seerr, SABnzbd, InfiniDysk 1.x and 2.x, Decypharr, qBittorrent, Gluetun, Jellyfin, Emby, Plex, Tautulli, Traefik, PostgreSQL, Byparr and rclone are tested against the real apps on every change. For usenet, the test runs its own small provider, so no real provider has been tested yet. For Decypharr, the test plays the part of Real-Debrid, so no real debrid service has been tested either. Plex is tested without an account, so nothing that needs one has been tested, in Tautulli either. Croft only checks Decypharr, Tautulli, Traefik, PostgreSQL and Byparr. It can't set them up or update them. It sees that Byparr answers, not that it gets past a challenge. It sees that Navidrome answers, not that it finds your music. The test keeps Lidarr away from the server that knows the artists, so nothing that needs that server has been tested. Croft lists every other container in the stack as not checked.

For finding books, Croft knows Bindery, LazyLibrarian and Chaptarr, which is still in beta. They are tested in the same way, with a small provider of search results that is part of the test. A person connects Bindery and Chaptarr to the other apps, and Croft checks those connections. Croft connects LazyLibrarian to Prowlarr, but can't see its folders or download clients.

## Try it

You need Linux, Go 1.27 and Node.js 26, and a user who can run `docker ps`.

```sh
cd web && npm ci && npm run build && cd ..
go build -o croft ./cmd/croft
```

| Command | What it does |
|---|---|
| `./croft use` | Lists the stacks on this machine. `croft use PROJECT` chooses the one that Croft looks after, and `croft use --all` chooses all containers |
| `./croft check` | Checks the stack and prints what it found |
| `./croft check --read-media` | Also reads about 1 MB of a real film from each source. Your provider can charge for that |
| `./croft check --fresh` | First asks Sonarr, Radarr and Prowlarr to check themselves again. What they say about themselves can be up to six hours old. They may send their own notifications. If Prowlarr uses a challenge solver, it also makes that open a website |
| `./croft trace "A Film (1999)"` | Follows one film from the request to your media server, and says where it stopped |
| `./croft fix` | Shows how Croft would fix a problem, and does it once you type your Croft password |
| `./croft update` | Lists the apps that have a newer image. With a container's name, it copies the app's data, updates it, checks it, and puts everything back if something broke |
| `./croft undo` | Takes back the last thing that Croft changed. After an update, everything the app accepted since then is lost, and Croft says so first |
| `./croft password` | Sets that password |
| `./croft history` | Lists what Croft changed |
| `./croft setup croft.yaml` | Builds a new stack from the apps you list, and links them to each other. If you change the list and run it again, Croft [changes the stack](docs/decisions/0011-how-croft-changes-a-stack-it-built.md) |
| `./croft compose croft.yaml` | Only prints the Compose file for that stack. [Decision 10](docs/decisions/0010-how-a-new-stack-is-laid-out.md) has an example |
| `./croft serve` | Shows the check on a page at `http://localhost:4747`. On that page you can also fix a problem, update an app, set up a new stack, and take back what you just did |
| `./croft key CONTAINER` | Saves an API key that Croft couldn't find by itself |
| `./croft mcp` | Lets an AI agent look at the stack |

Croft looks after one stack, and never looks into another. If it built one, that is the one. Otherwise it asks you to choose before it looks into any app. In a script, set `CROFT_STACK` to the name of the Compose project, or to `all containers`.

A new stack can stand beside one that you have. Its containers are called `croft-radarr` and so on, and each app gets a port that nothing else uses. The plan shows the ports. Give the new stack a folder that the other one doesn't use. [Decision 25](docs/decisions/0025-croft-looks-after-one-stack.md) says more.

To try another media server, add `emby` to the `apps` in `croft.yaml` and run `croft setup` again. It gets the same library and its own port, and the first server stays as it is. Accounts and watch history don't move with it.

Croft asks for your password before every change, on the page too, and shows the exact commands first. Don't give the password to an AI agent. It can't stop a program that already runs as you. Such a program could change Croft's files, or use Docker without Croft.

Croft reads API keys from the apps' own settings where it can. It never writes a key to its output.

Only this machine can open the page. To see it from another computer, use an SSH tunnel:

```sh
ssh -L 4747:localhost:4747 YOUR_SERVER
```

To add Croft to an agent that supports MCP, give it the command `/path/to/croft mcp`. The agent can look, and it can't change anything. It can find out where a film got stuck. It can read the last lines of an app's log, where Croft hides keys, passwords and email addresses. For a problem that Croft can fix, it gives you the `croft fix` command to approve.

## What it doesn't do

Croft doesn't supply content, and it doesn't recommend or link to places to get it.

## Licence

[Apache-2.0](LICENSE)

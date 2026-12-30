<p align="center">
  <a href="https://odio.love"><img src="https://odio.love/logo.png" alt="odio" width="160" /></a>   
  </p>
  <h1 align="center">go-mpd-discplayer</h1>
  <p align="center"><em>CDs, USB and webradios for MPD</em></p>
  <p align="center">
  <a href="https://github.com/b0bbywan/go-mpd-discplayer/releases"><img src="https://img.shields.io/github/v/release/b0bbywan/go-mpd-discplayer?include_prereleases" alt="Release" /></a>
  <a href="https://github.com/b0bbywan/go-mpd-discplayer/blob/main/LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue" alt="License" /></a>
  <a href="https://github.com/b0bbywan/go-mpd-discplayer/actions/workflows/build.yml"><img src="https://github.com/b0bbywan/go-mpd-discplayer/actions/workflows/build.yml/badge.svg" alt="Build" /></a>
  <a href="https://goreportcard.com/report/github.com/b0bbywan/go-mpd-discplayer"><img src="https://goreportcard.com/badge/github.com/b0bbywan/go-mpd-discplayer" alt="Go Report Card" /></a>
  <a href="https://pkg.go.dev/github.com/b0bbywan/go-mpd-discplayer"><img src="https://pkg.go.dev/badge/github.com/b0bbywan/go-mpd-discplayer.svg" alt="Go Reference" /></a>
  <a href="https://github.com/sponsors/b0bbywan"><img src="https://img.shields.io/github/sponsors/b0bbywan?label=Sponsor&logo=GitHub" alt="GitHub Sponsors" /></a>   
  </p>
  <p align="center">
  <a href="https://docs.odio.love/guides/audio-cd/"><img src="https://img.shields.io/badge/Audio%20CD-F18D00" alt="Audio CD autoplay" /></a>
  <a href="https://docs.odio.love/guides/usb-flashdrives/"><img src="https://img.shields.io/badge/USB%20autoplay-2C2C2C?logo=usb&logoColor=white" alt="USB autoplay" /></a>
  <a href="https://docs.odio.love/disc-player/disc-cuer/"><img src="https://img.shields.io/badge/disc--cuer-5B21B6" alt="disc-cuer" /></a>
  <a href="https://docs.odio.love/guides/audio-notifications/"><img src="https://img.shields.io/badge/Audio%20notifications-E60023" alt="Audio notifications" /></a>   
  </p>
  <p align="center">   
  Part of the <a href="https://odio.love">odio</a> project — <a href="https://docs.odio.love/disc-player/overview/">full documentation</a>.
  </p>
  <p align="center">
  <a href="https://go.dev/"><img src="https://img.shields.io/badge/Go-00ADD8?logo=go&logoColor=white" alt="Go" /></a>
  <a href="https://www.musicpd.org/"><img src="https://img.shields.io/badge/MPD-F18D00" alt="MPD" /></a>
  <a href="https://github.com/features/actions"><img src="https://img.shields.io/badge/GitHub%20Actions-2088FF?logo=githubactions&logoColor=white" alt="GitHub Actions" /></a>
  <a href="https://docs.odio.love/disc-player/installation/"><img src="https://img.shields.io/badge/deb-A81D33?logo=debian&logoColor=white" alt="deb" /></a>
  </p>

`mpd-discplayer` is a Go-based client designed for seamless integration with MPD (Music Player Daemon). It automates disc and USB playback by generating CUE files for audio discs and managing removable media. It also handles disconnections gracefully and provides configurable audio notifications.

<img width="1076" height="924" alt="image" src="https://github.com/user-attachments/assets/af7ff85f-4202-4117-b836-ecf3c09ea207" /> 



## Features

- **Automated Audio Disc Playback:** Detects and plays inserted audio discs using `go-disc-cuer` for CUE file generation.
- **USB Media Playback:** Monitors removable USB drives and plays media files on the MPD server. What is playing goes on until the MPD database holds the files of the drive.
- **Disc Kept Across Restarts:** At startup, a disc already playing is read from the MPD queue, never from the drive, which would interrupt it. Any other disc is read from the drive. Its id is kept with its drive in `$XDG_RUNTIME_DIR/mpd-discplayer/disc.json` for MPD before 0.24, which does not tell the CUE file it loaded.
- **Removal at Any Time:** A disc or a USB drive removed while it is being added, during the metadata lookup or the MPD database update, is dropped at once, and what was playing goes on.
- **Web UI:** Shows what is playing and controls the discs, the USB drives and the streams from a browser.
- **Webradios:** Saves webradios in a playlist of MPD, which other MPD clients can play too.
- **Robust Reconnection Logic:** Automatically reconnects to the MPD server if the connection is lost. MPD may also start after `mpd-discplayer`: the discs and USB drives plugged in meanwhile are handled once it answers.
- **Flexible Configuration:** Supports configuration via YAML files or environment variables.
- **Audio Notifications:** Plays sound notifications for device events (insertion, removal) and critical errors.

## Installation

### From the apt repository (Debian/Raspberry Pi OS)

```bash
curl -fsSL https://apt.odio.love/key.gpg | sudo gpg --dearmor -o /usr/share/keyrings/odio.gpg
echo "deb [signed-by=/usr/share/keyrings/odio.gpg] https://apt.odio.love stable main" | sudo tee /etc/apt/sources.list.d/odio.list
sudo apt update
sudo apt install mpd-discplayer
```

### From a release binary

Download the binary for your architecture from the [releases page](https://github.com/b0bbywan/go-mpd-discplayer/releases) and install the required runtime libraries:

```bash
# Debian / Raspberry Pi OS (mpd brings libcdio-paranoia for CD playback)
sudo apt install libudev1
```

### Build from source

#### Native build (on the target machine)

Install the dev libraries first:

```bash
# Debian
sudo apt install gcc libudev-dev

# Fedora
sudo dnf install gcc systemd-devel
```

Then:

```bash
git clone https://github.com/b0bbywan/go-mpd-discplayer.git
cd go-mpd-discplayer

go build -o mpd-discplayer .
```

#### Cross-compilation (Docker multi-arch)

Requires Docker with buildx and QEMU support. `.deb` packaging requires [nfpm](https://nfpm.goreleaser.com/).

```bash
git clone https://github.com/b0bbywan/go-mpd-discplayer.git
cd go-mpd-discplayer
make setup

# Build for all architectures (amd64, arm64, armv6)
make build-all

# Or for a specific architecture
make build-arm64
make build-armv6   # every 32-bit Raspberry Pi, from the Pi 1 / Zero

# Build .deb packages (requires nfpm, binaries must exist in dist/)
make deb-all       # build-all + deb for all architectures
make deb-armv6     # deb only, binary must already be in dist/

# Build Arch Linux packages (same requirements)
make arch-amd64    # x86_64
make arch-arm64    # aarch64
```

Binaries are output to `dist/`.

## Usage

Once installed, `mpd-discplayer` automatically detects devices and interacts with the MPD server. Run the following command to start:

```bash
./mpd-discplayer
```

### Command-line Commands
Without command, `mpd-discplayer` runs as a daemon. The following commands run a single action on the disc player and exit, using the same configuration and MPD connection as the daemon.

| Command | Description |
|---|---|
| `disc play [--device <device>]` | Clear the MPD queue, load the disc (from its CUE file when available, as individual CDDA tracks otherwise) and start playback |
| `disc stop` | Stop playback if a disc track is playing. The queue is left untouched |
| `disc clear` | Stop playback if a disc track is playing, then remove the disc tracks from the queue |
| `disc eject [--device <device>]` | Same as `disc clear`, then eject the disc. Useful for drives without an eject button, or to eject from a UI |
| `mount list` | List the USB storages mounted in MPD, one per line: the mount name, then the storage |
| `mount play <name>` | Update the MPD database with the files of the USB storage mounted as `<name>`, then replace the queue with them and start playback. What is playing goes on until the update is done |
| `mount stop <name>` | Stop playback if a file of the USB storage is playing. The queue is left untouched |
| `mount clear <name>` | Stop playback if a file of the USB storage is playing, then remove its files from the queue |
| `mount eject <name>` | Same as `mount clear <name>`, then unmount it from MPD, so it can be unplugged safely |
| `stream play <url>` | Clear the MPD queue, add the URL, a webradio for instance, and start playback |
| `play` | Resume playback, or start the queue again after a `stop` |
| `pause` | Pause playback, whatever is playing |
| `next`, `previous` | Play the next or the previous song of the queue. Both fail when nothing is playing |
| `stop` | Stop playback, whatever is playing. The queue is left untouched |
| `status` | Print the playback state, one `key: value` per line with the keys of [`GET /player/status`](#web-api) and leaving out what is missing, then one `mounts: <name>\t<storage>` line per USB storage mounted in MPD. The disc and the covers are left out: only the daemon knows the disc and serves the covers |

| Option | Description |
|---|---|
| `--device <device>` | Disc device used by `disc play` and `disc eject` (default: the drive holding an audio disc for `disc play`, a disc of any kind for `disc eject`, or the only drive when its tray is empty; fails when no drive or several drives hold one) |
| `--version` | Print version and exit |
| `-h`, `--help` | Display help |

```bash
./mpd-discplayer disc eject
./mpd-discplayer disc play --device /dev/sr1
./mpd-discplayer stream play https://stream.example.com/radio.mp3
./mpd-discplayer mount eject MYUSB
./mpd-discplayer status
```

```
$ ./mpd-discplayer status
state: play
source: disc
title: Bruxelles
artist: Benabar
album: Reprise des negociations
position: 4
length: 12
elapsed: 102.3
duration: 224
mounts: MUSIC	udisks://by-uuid-3A4F-1C2B
```

The `mount` commands only see USB storages mounted by MPD, with `MountConfig: mpd`. With the `symlink` method, MPD mounts nothing: `mount list` is empty and the other `mount` commands fail.

The options `--play`, `--stop` and `--eject` of previous versions still work but are deprecated: use `disc play`, `disc clear` and `disc eject` instead.

### Web UI
When the web API is enabled (see [Web API Options](#web-api-options)), the daemon serves a page at its root, http://127.0.0.1:8019/ by default. It shows the current song with its cover, full screen on a click, the disc and the USB storages mounted in MPD, kept up to date as they change, and plays, pauses, skips, stops and ejects them. It also plays the URL of a stream, and lists, plays, saves, edits and removes the [webradios](#webradios). It searches others in [Radio Browser](https://www.radio-browser.info/), by name, country, language and genre, to play them, or save them with their star. The ones saved that match come first. The countries are in the language of the browser. With the `symlink` mount method, the USB drives are not listed.

Behind a reverse proxy, serve it from the Unix socket. When it is under a path, the proxy has to remove that path from the requests and to send it in `X-Forwarded-Prefix`, which is ignored on the TCP port. `GET /events`, a stream the page stays connected to, must not be buffered.

### Webradios
The webradios are saved in the playlist `Webradios.m3u` of the playlist folder of MPD (see `MPDPlaylistFolder`), so any MPD client can play them. They are managed from the web UI and the web API only, while the daemon runs: it reads the playlist again before each change, and when MPD tells another client changed a playlist. Each one is written in the format of [WebradioDB](https://github.com/jcorporation/webradiodb) and myMPD, its name on the `#EXTINF` line, the other fields on their own comment lines, MPD skipping them:

```
#EXTM3U
#EXTINF:-1,FIP
#EXTGENRE:Jazz, World Music
#EXTIMG:https://example.org/fip.webp
#COUNTRY:France
#CODEC:MP3
#BITRATE:128
http://direct.fipradio.fr/live/fip-midfi.mp3
```

The comment lines the daemon does not know are kept. Adding an entry from another MPD client keeps them too, but removing or moving one rewrites the playlist without any comment line: the names and the logos are lost.

### Web API
When enabled (see [Web API Options](#web-api-options)), the daemon exposes the same actions over HTTP. Like the commands without `--device`, the API finds the drive holding the disc:

| Route | Action |
|---|---|
| `POST /player/disc/play` | Same as `disc play`, on the drive holding an audio disc |
| `POST /player/disc/stop` | Same as `disc stop` |
| `POST /player/disc/clear` | Same as `disc clear` |
| `POST /player/disc/eject` | Same as `disc eject`, on the drive holding a disc of any kind, or the only drive when its tray is empty |
| `GET /player/mounts` | Same as `mount list`, as JSON: `[{"name": "MYUSB", "storage": "udisks://..."}]`, from what the daemon knows like the status |
| `POST /player/mounts/{name}/play` | Same as `mount play <name>` |
| `POST /player/mounts/{name}/stop` | Same as `mount stop <name>` |
| `POST /player/mounts/{name}/clear` | Same as `mount clear <name>` |
| `POST /player/mounts/{name}/eject` | Same as `mount eject <name>` |
| `POST /player/stream/play` | Same as `stream play`, for an `http` or `https` URL only. JSON body: `{"url": "<url>"}`, or a webradio found by a search as is |
| `GET /player/webradios` | The webradios saved, as JSON (see below) |
| `POST /player/webradios` | Save a webradio, given as JSON like in the list without its `id`. Answers `201 Created` with the webradio |
| `PUT /player/webradios/{id}` | Replace the webradio `id`, given as for `POST`: a field left out is cleared. Answers `200 OK` with the webradio, its `id` changing with its URL |
| `PATCH /player/webradios/{id}` | Change the fields given of the webradio `id`: a field left out or `null` is kept, an empty one (`0` for `bitrate`) is cleared; `name` and `url` cannot be cleared. The result is checked as a whole: for a webradio another client added without a `name`, give one. Answers `200 OK` like `PUT` |
| `DELETE /player/webradios/{id}` | Remove the webradio `id`. Answers `204 No Content` |
| `POST /player/webradios/{id}/play` | Play the webradio `id` alone |
| `GET /webradios/radiobrowser` | Search the webradios of [Radio Browser](https://www.radio-browser.info/), as JSON (see below) |
| `GET /webradios/radiobrowser/{filter}` | The values to search with, `filter` being `countries`, `languages` or `genres`, as JSON (see below) |
| `POST /player/play`, `/pause`, `/next`, `/previous`, `/stop` | Same as `play`, `pause`, `next`, `previous` and `stop`. Each keeps a disc or a USB storage still being loaded from starting |
| `GET /player/status` | Playback state, disc in the drive and USB storages mounted in MPD, as JSON (see below) |
| `GET /player/cover` | Cover of the current song, read from MPD, for a song of a USB storage or of the MPD library. Use the URL given in the status |
| `GET /discs/{id}/cover` | Cover of the disc `id` from the CUE cache, as JPEG. Use the URL given in the status |

With the `symlink` mount method, the mount list is empty and the other mount routes answer `404`.

`GET /player/webradios` lists the webradios in the order of the playlist:

```json
[{
  "id": "c38d77dffe357b2d",
  "name": "FIP",
  "url": "http://direct.fipradio.fr/live/fip-midfi.mp3",
  "genre": "Jazz, World Music",
  "image": "https://example.org/fip.webp",
  "homepage": "https://www.radiofrance.fr/fip",
  "country": "France",
  "region": null,
  "language": "French",
  "description": null,
  "codec": "MP3",
  "bitrate": 128,
  "radiobrowser_uuid": null
}]
```

- `id` identifies the webradio by its URL: a URL is saved once, saving it again answers `409 Conflict`.
- `name` and `url` are required to save one, `url`, `image` and `homepage` being `http` or `https` URLs. A webradio added by another client may have no `name`.
- `image` is the URL of its logo, `radiobrowser_uuid` its id in [radio-browser](https://www.radio-browser.info/). A field is `null` when unknown.

Without the playlist folder, the `/player/webradios` routes answer `404`.

`GET /webradios/radiobrowser?genre=jazz&countrycode=FR&limit=1` answers with a page of the webradios found:

```json
{
  "webradios": [{
    "id": "28ffc19ac40af726",
    "name": "FIP Jazz",
    "url": "http://icecast.radiofrance.fr/fipjazz-hifi.aac",
    "genre": "aac, jazz, public radio, radio france",
    "image": "https://www.fip.fr/dist/favicons/logo-120.png",
    "homepage": "https://www.fip.fr/jazz/webradio",
    "country": "France",
    "region": null,
    "language": "french",
    "description": null,
    "codec": "AAC",
    "bitrate": 192,
    "radiobrowser_uuid": "5b9ceedf-eb85-11e9-a96c-52543be04c81"
  }],
  "limit": 1,
  "offset": 0,
  "next_offset": 1
}
```

- Each filter is optional: `name`, `genre` and `language` (in English) match a part of the value, `countrycode` is an ISO 3166-1 code of two letters, `codec` a codec such as `MP3`, `bitrate_min` in kbit/s. The webradios known as broken are left out.
- `order`: `popularity` (default) and `bitrate`, the highest first, or `name`.
- `limit`: size of a page, `20` by default, up to `100`. Ask the next page with `next_offset` as the `offset`; it is `null` on the last one. A page may hold less than `limit`: a webradio without a name or an `http` or `https` URL is left out.
- A webradio found can be given as is to `POST /player/webradios` to save it, and to `POST /player/stream/play` to play it. Its `id` is the one it is saved with: found in `GET /player/webradios`, it is saved already.
- An invalid or unknown parameter answers `400`, `502` tells that Radio Browser cannot be reached, `404` that it is disabled (see [Webradio Options](#webradio-options)).

`GET /webradios/radiobrowser/genres?name=jazz&limit=1` answers with a page of the genres, the ones of the most webradios first:

```json
{
  "values": [{"value": "jazz", "name": "jazz", "webradios": 1200}],
  "limit": 1,
  "offset": 0,
  "next_offset": 1
}
```

- `value` is what the search takes: as `countrycode` for the `countries`, `language` for the `languages`, `genre` for the `genres`. `name` is in English.
- `name`, `limit` and `offset` are the ones of the search. The countries take none: they are listed whole.

As Radio Browser asks, the daemon tells it when a webradio with a `radiobrowser_uuid` is played from the web API or the web UI, saved or not: it ranks them by their plays. The playback does not wait for it.

`GET /player/status` answers from what the daemon knows, without asking MPD: it watches the MPD playback, queue and mounts, and reads them all again each time it connects to MPD. A storage mounted or unmounted in MPD by another client, `mpc` or the `mount` commands, is seen too:

```json
{
  "playback": {
    "at": "2026-10-24T17:46:02.345Z",
    "state": "play",
    "source": "disc",
    "mount": null,
    "title": "Bruxelles",
    "artist": "Benabar",
    "album": "Reprise des negociations",
    "name": null,
    "url": null,
    "position": 4,
    "length": 12,
    "elapsed": 102.3,
    "duration": 224,
    "cover": "discs/9c0bf40c/cover?v=1761327962345"
  },
  "disc": {
    "id": "9c0bf40c",
    "device": "/dev/sr0",
    "status": "ready",
    "album": "Reprise des negociations",
    "artist": "Benabar",
    "date": "2005",
    "genre": "Chanson",
    "tracks": ["Le diner", "Maritie et Gilbert Carpentier", "..."],
    "cover": "discs/9c0bf40c/cover?v=1761327962345"
  },
  "mounts": [{"name": "MUSIC", "storage": "udisks://by-uuid-3A4F-1C2B"}]
}
```

`playback`:
- `at`: when the state was read from MPD, in UTC: `elapsed` is the time played at that moment. While playing, add the time since `at` to get the time played now.
- `state`: `play`, `pause` or `stop`.
- `source`: where the current song comes from: `disc`, `mount` (its name in `mount`), `stream` (its URL in `url`, the station name in `name` when the webradio sends one) or `library`.
- `position`: position of the current song in the queue, from 1; `length`: number of songs in the queue.
- `elapsed` and `duration` are in seconds; `duration` is `null` for a stream, and for the first seconds of a disc while the drive spins up.
- `cover`: URL of the cover of the current song, relative to the root of the API: the one of `disc` for a disc, `GET /player/cover` for a song of a USB storage or of the library. A stream has the `image` of its webradio, an absolute URL: the one saved, or else the one given to `POST /player/stream/play`, until the daemon restarts. It is `null` for another stream. The daemon reads the cover when it is asked for, the picture embedded in the file or else the image MPD finds in its folder, such as `cover.jpg`: the URL answers `404` when the song has none, or is no longer the current one. It changes with the song: asked with its `v` parameter, the cover can be cached for a day, and its absence for 5 minutes.
- A field is `null` when there is no current song, or when the tag is missing.

`disc`, `null` without an audio disc in a drive:
- `status`: `resolving` while the disc metadata is looked up after insertion, only `device` being known, then `ready`, even when MPD failed to play it.
- `id`: the disc id in the CUE cache; `album`, `artist`, `date`, `genre` and `tracks` (the track titles, in order) come from its CUE file. A disc unknown to GNUDB and MusicBrainz has no `id` nor metadata, and one empty title per track.
- `cover`: URL of the cover, `null` without one. It is relative to the root of the API, so it also resolves behind a proxy prefix. It changes with the cover: asked with its `v` parameter, the cover can be cached forever; without, the client checks it each time.

`mounts`: the USB storages mounted in MPD, the same list as `GET /player/mounts`.

Ejecting a drive other than the one of `disc`, an empty one for instance, leaves the disc playing: MPD plays a single disc.

A successful action answers `202 Accepted`. When MPD cannot be reached or fails the request, a route answers `502 Bad Gateway`; so do `GET /player/status` and `GET /player/mounts` while the daemon is not connected to MPD. When no drive or several drives hold a disc, or the TOC of the drive cannot be read, an action answers `409 Conflict`, an unknown mount name or webradio id, or a missing cover `404`, an invalid request body `400`, `413` or `415`, other failures `500`, with the error as plain text. CORS allows any origin.

```bash
curl -X POST http://127.0.0.1:8019/player/disc/eject
curl http://127.0.0.1:8019/player/status
curl http://127.0.0.1:8019/player/mounts
curl -o cover.jpg http://127.0.0.1:8019/discs/9c0bf40c/cover
curl -X POST http://127.0.0.1:8019/player/mounts/MYUSB/play
curl -X POST -H 'Content-Type: application/json' -d '{"url": "https://stream.example.com/radio.mp3"}' http://127.0.0.1:8019/player/stream/play
curl -X POST --unix-socket /run/user/1000/mpd-discplayer.sock http://localhost/player/disc/eject
```

### Using Systemd (Optional)
To run mpd-discplayer as a systemd service:

```bash
sudo cp share/mpd-discplayer.service /usr/lib/systemd/user/
systemctl --user daemon-reload
systemctl --user enable mpd-discplayer # enable on user login
systemctl --user start mpd-discplayer
```

## MPD Configuration
- To enable MPD-Discplayer some configuration is necessary :
	- It's recommended to run mpd and mpd-discplayer with the same user:
		- MPD-Discplayer needs to be able to write in MPD music_directory (at least in `MPDCueSubfolder`  for cue file storage and `MPDUSBSubfolder` for `symlink` mounting.
		- MPD also needs to be able to read files and directories created by MPD-Discplayer
	- **Disc Plyback**:
		- `input { plugin "cdio_paranoia" }`: allow MPD to play audio disc
		- `playlist_plugin { name "cue" enabled "true" as_folder "true" }`: allow audio disc covers display in MPD clients
	- **USB Playback**: Those settings are only necessary if using `mpd` mounting, `symlink` mounting doesn't need it.
		- `neighbors { plugin "udisks" }`: Enable udisk mounting MPD feature
		- `database { plugin "simple" path "~/.local/share/mpd/db" cache_directory "~/.local/share/mpd/cache" }`: Mandatory with neighbors plugins. Old `db_file` setting won't work with neighbors plugins
		- **Headless / Polkit rule**: In a headless setup, udisks2 may deny mount requests from the MPD user. Add the following rule to `/etc/polkit-1/rules.d/80-mpd-udisks.rules` (replace `<target_user>` with the user running mpd-discplayer):

```javascript
polkit.addRule(function(action, subject) {
  if ((action.id == "org.freedesktop.udisks2.filesystem-mount" ||
       action.id == "org.freedesktop.udisks2.filesystem-mount-other-seat") &&
      subject.user == "<target_user>") {
      return polkit.Result.YES;
  }
});
```

```
# Database #######################################################################
#
database {
	plugin "simple"
	path "~/.local/share/mpd/db"
	cache_directory "~/.local/share/mpd/cache"
}

# Input #######################################################################
#
input {
	plugin	"cdio_paranoia"
}
#
###############################################################################

# Neighbors ###################################################################
#
neighbors {
	plugin "udisks"
}
#
# #############################################################################

# Playlist Plugin #############################################################
#
playlist_plugin {
	name "cue"
	enabled "true"
	as_folder "true"
}
#
###############################################################################
```

## Configuration

`mpd-discplayer` can be configured using a YAML configuration file or environment variables. This allows flexibility in managing settings for both the MPD server connection and the `disc-cuer` tool. Below is a detailed explanation of the configuration options and how to use them.
Visit [go-disc-cuer](https://github.com/b0bbywan/go-disc-cuer/) for more informations

### Configuration File

The configuration file is expected in one of the following locations:
1. `/etc/mpd-discplayer/config.yaml` (system-wide configuration)
2. `~/.config/mpd-discplayer/config.yaml` (user-specific configuration)

The file should be written in YAML format, and a sample structure is shown below:

```yaml
gnuHelloEmail: "your-email@example.com"
gnuDbUrl: "https://gnudb.gnudb.org"
httpTimeout: "10s"
coverArtTimeout: "30s"

MPDConnection:
  Type: "tcp"
  Address: "127.0.0.1:6600"
  ReconnectWait: 30
MPDLibraryFolder: "/var/lib/mpd/music"
MPDPlaylistFolder: ""
DiscSpeed: 12
SoundsLocation: "/usr/local/share/mpd-discplayer"
AudioBackend: "pulse"
PulseServer: ""
MountConfig: "mpd"
MPDCueSubfolder: ".disc-cuer"
MPDUSBSubfolder: ".udisks"
Schedule: {}
API:
  Enabled: false
  Bind: "127.0.0.1"
  Port: 8019
  Socket: ""
Webradios:
  RadioBrowser:
    Enabled: true

```

#### MPD Connection Options
Under the MPDConnection key, you configure how mpd-discplayer connects to the MPD server:

- **Type**:
The type of connection to use. Supported values:
	- `"unix"`: For a Unix socket connection *(recommended as it enables MPD music_directory self discovery to set the directory for cue file and USB symlink mounting)*
	- `"tcp"`: For a TCP connection over the network. (default)

- **Address**:
	- For Type: `"unix"`, this is the path to the MPD socket file (e.g., `/var/run/mpd/socket` ) *(recommended)*.
	- For Type: `"tcp"`, this is the <hostname>:<port> of the MPD server (e.g., `127.0.0.1:6600`) *(default)*.

#### Mouting Options
For USB stick support, the content of the stick must be made available in MPD database. MPD-Discplayer supports the native mpd mouting feature, or symlinks for MPD servers that do not support this feature.
- **MountConfig**:
	- `mpd`
	- `symlink`
- **MPDLibraryFolder**: path to MPD music_directory *(self discovered when using MPD unix socket)*. Over TCP it has to be the one of MPD, which then loads the disc CUE files from its library only: otherwise discs play without metadata
- **MPDPlaylistFolder**: path to MPD playlist_directory, where the [webradios](#webradios) are saved *(self discovered when using MPD unix socket)*. The daemon has to be allowed to write in it. Over TCP, without it, the webradios are not available, and the web UI only plays a stream.
- **MPDUSBSubfolder**: path inside `MPDLibraryFolder` to store symlinks to usb original mountpoints. Only with `MountConfig: "symlink"`, not used with `MountConfig: "mpd"`

#### Schedule Option
The Schedule option allows you to automate playback of MPD-compatible URIs based on a cron schedule. It currently supports the following:
	- **Webradio** URIs (e.g., HTTP streams).
	- **Audio CDs** (using cdda:// protocol).
	- **USB devices** (using mount points or symlinks).
	- **MPD Database** (use `mpc listall` to list MPD Database)

Incompatible cron will be discarded and logged on startup. A notification will be trigerred before starting the scheduled playback and if an error happens while loading the uri.

Example configuration:

```yaml
Schedule:
  # Play a reggae radio stream on weekdays at 6:30 AM
  "30 6 * * 1-5": "//hd.lagrosseradio.info/lagrosseradio-reggae-192.mp3"
  # Play an audio CD on Saturdays at 9:00 AM
  "0 9 * * 6": "cdda://"
  # Play from a USB device (symlink mount) on Sundays at 9:00 PM
  "0 21 * * 7": ".udisks/{usb_label}"
  # Play from an MPD-mounted USB device on Sundays at 9:00 PM
  "0 21 * * 7": "{usb_label}"

```
Note: Ensure that the `usb_label` matches the label of the USB device. For audio CDs, only `cdda://` protocol is supported for now.

#### Notifications Options
- **AudioBackend**: `"pulse"` *(default)*, `"alsa"` (tries PulseAudio first, ALSA when no server is reachable) or `"none"` (disable notifications).
- **PulseServer**: Check [Pulseaudio Server String doc](https://www.freedesktop.org/wiki/Software/PulseAudio/Documentation/User/ServerStrings/)
- **SoundsLocation**: `"/usr/local/share/mpd-discplayer"` *(default)*. No default sounds are provided at the moment. Notifications expect `in.pcm`, `out.pcm` and `error.pcm` to be present in the specified folder or notifications will be disabled.

#### Web API Options
The web API and the web UI are disabled by default. Under the `API` key:
- **Enabled**: `false` *(default)*. Set to `true` to start the web API and the web UI with the daemon. Neither has authentication: whoever reaches the listener controls the playback.
- **Bind**: `"127.0.0.1"` *(default)*. Address of the TCP listener, `"0.0.0.0"` to listen on all interfaces.
- **Port**: `8019` *(default)*. Port of the TCP listener, `0` disables it.
- **Socket**: `""` *(default, none)*. Unix socket to serve on too, for a reverse proxy running as the same user. A socket left behind by a previous run is replaced.

#### Webradio Options
Under the `Webradios` key:
- **RadioBrowser.Enabled**: `true` *(default)*. Set to `false` to disable the search of the web API and the web UI in [Radio Browser](https://www.radio-browser.info/), and to stop telling it the webradios played. The daemon only calls it for these two, so never while the web API is disabled.

### Environment Variables

If a configuration file is not provided, you can use environment variables to set the same options. Below is the list of supported variables and their defaults (if applicable):

| Environment Variable           | YAML equivalent                          | Default Value                  |
|--------------------------------|--------------------------------------|--------------------------------|
| `MPD_DISCPLAYER_GNUHELLOEMAIL`     | `gnuHelloEmail`      | *(no default,  empty value disable the integration)*      |
| `MPD_DISCPLAYER_GNUDBURL`          | `gnuDbUrl`           | `https://gnudb.gnudb.org`    |
| `MPD_DISCPLAYER_HTTPTIMEOUT`       | `httpTimeout`        | `10s` (one GNUDB or MusicBrainz request, in seconds without a unit) |
| `MPD_DISCPLAYER_COVERARTTIMEOUT`   | `coverArtTimeout`    | `30s` (one cover download, in seconds without a unit) |
| `MPD_DISCPLAYER_MPDCONNECTION_TYPE`         | `MPDConnection.Type` | `tcp`                        |
| `MPD_DISCPLAYER_MPDCONNECTION_ADDRESS`      | `MPDConnection.Address` | `127.0.0.1:6600`   |
| `MPD_DISCPLAYER_MPDCONNECTION_RECONNECTWAIT`      | `MPDConnection.ReconnectWait` | `30` (in seconds)          |
| `MPD_DISCPLAYER_MPDLIBRARYFOLDER` | `MPDLibraryFolder` | `/var/lib/mpd/music` |
| `MPD_DISCPLAYER_MPDPLAYLISTFOLDER` | `MPDPlaylistFolder` | *(Default to `""`, the one of MPD)* |
| `MPD_DISCPLAYER_DISCSPEED` | `DiscSpeed` | `12` |
| `MPD_DISCPLAYER_SOUNDSLOCATION` | `SoundsLocation` | `/usr/local/share/mpd-discplayer` |
| `MPD_DISCPLAYER_AUDIOBACKEND` | `AudioBackend` | `pulse` |
| `MPD_DISCPLAYER_PULSESERVER` | `PulseServer` | *(Default to `""`, e.g. local pulseaudio unix socket)* | `MPD_DISCPLAYER_MOUNTCONFIG` | `MountConfig` | `mpd`
| `MPD_DISCPLAYER_MPDCUESUBFOLDER` | `MPDCueSubfolder` | `.disc-cuer` |
| `MPD_DISCPLAYER_MPDUSBSUBFOLDER` | `MPDUSBSubfolder` | `.udisks` |
| *(Unsupported)* | `Schedule` | *{}  (empty, disables scheduling)* |

#### Priority of Configuration
The configuration is loaded in the following order of priority:
- Environment variables (highest priority)
- User-specific configuration file (~/.config/mpd-discplayer/config.yml)
- System-wide configuration file (/etc/mpd-discplayer/config.yml)

## License
This project is licensed under the MIT License - see the LICENSE file for details.

## Contributing
Contributions are welcome! Feel free to fork this repository, make changes, and create a pull request.

## Acknowledgments
Thanks to [gompd](https://github.com/fhs/gompd) for the underlying MPD client implementation.

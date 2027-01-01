# Archive integration

!!! note "Internet Archive search is off by default"
    Internet Archive search is available starting with ResFork v0.7.0 and is off by default. See [Internet Archive search](#internet-archive-search). The Internet Archive account credentials described below are available starting with ResFork v0.6.0.

## Available today: direct URL fetch

Today, ResFork can download one file from an HTTP or HTTPS URL that the user supplies. Use [`resfork fetch`](cli.md#fetch), [`POST /api/fetch`](api.md#post-apifetch), or **Fetch URL** on the web UI **Add files** page.

```sh
resfork fetch --dir /srv/mac/incoming --unpack https://example.com/game.sit
```

- The download happens only when a user sends a fetch request. ResFork doesn't search or crawl websites.
- The request identifies itself with the User-Agent `ResFork/<version>`, for example `ResFork/0.9.0`.
- Without configured credentials, the server sends no site account credentials.
- ResFork doesn't store cookies received from a site for later requests.
- The file is saved through a temporary file and then renamed into place. An existing file is kept unless the user chooses to overwrite it.
- The default size limit is 512 MiB. Connecting times out after 30 seconds, and the whole download after 10 minutes. ResFork stops after 10 redirects.
- Loopback, private, link-local, unique-local, carrier-grade NAT, multicast, and unspecified addresses are blocked, including when a redirect leads to one. Only the server administrator can allow them with `--allow-private-fetch`.
- A non-success HTTP response ends the download with an error.
- The result includes the original URL and the final URL after redirects.

## Downloading with your Internet Archive account

On December 30, 2026, a live test with a real Internet Archive account passed using access and secret keys to download a public file. Restricted items, login cookies, and saving keys through the API have not been tested live.

You can configure your own Internet Archive S3-style access key and secret key from [archive.org S3 keys](https://archive.org/account/s3.php). See [Internet Archive credentials](configuration.md#internet-archive-credentials) for environment variables, Docker secrets, and config files.

- ResFork sends the keys as `Authorization: LOW <access key>:<secret key>`, as described in the [Internet Archive S3 API](https://archive.org/developers/ias3.html).
- It sends them only over HTTPS on the standard port to `archive.org` and its subdomains, such as `dn790001.ca.archive.org`. The download must start at one of these addresses.
- If a redirect goes to another host, uses HTTP, or uses a different port, ResFork removes the credentials. They stay removed for the rest of that redirect chain. The existing private-address protections still apply to every request.
- Use `resfork fetch --anonymous`, or `"anonymous": true` in `POST /api/fetch`, to download once without your credentials.
- ResFork doesn't accept or store your Internet Archive password.
- If Internet Archive responds with 401 or 403, or redirects to its login page, ResFork returns an error explaining what to check. It doesn't save that response as a file.
- Your account's permissions on Internet Archive still determine which files you can download.

The [Internet Archive credentials guide](https://archive.org/developers/tutorial-get-ia-credentials.html) says that downloading access-restricted content requires logged-in cookies. ResFork supports optional cookies from your own account alongside the S3 keys, with the same host and redirect rules.

## Internet Archive search

ResFork can search Internet Archive, list the files in one item, and download one file. This is **off by default**. An administrator turns it on with `archive_internet_archive_enabled: true` or `--archive-internet-archive-enabled` on the server. For the command line, use `--config` with that setting, or `--enable-internet-archive` for one command. While it's off, ResFork sends no request to Internet Archive for these features and returns an error saying it's turned off.

Use [`resfork archive`](cli.md#archive) or the [`/api/archive/` routes](api.md#get-apiarchiveconnectors). You can also use the [web UI](#searching-in-the-web-ui). The mobile apps don't have these features yet.

- **Only when you ask.** A search, listing, or download happens only when a user starts it. ResFork doesn't crawl, index, or check Internet Archive in the background.
- **Public APIs.** Search uses [Advanced Search](https://archive.org/advancedsearch.php) with JSON output. Listings use the [metadata API](https://archive.org/developers/md-read.html). Downloads use `https://archive.org/download/`.
- **Software by default.** Search looks only at software items. Use `--all-media` or `all_media=true` to search everything. Your search text is matched as a phrase.
- **One page at a time.** Each search asks for one page, 25 results by default and up to 100. The next page is loaded only when asked for.
- **Links back.** Every result, listing, and download includes the item page link, `https://archive.org/details/<identifier>`.
- **Derived files.** Derived copies and metadata files are hidden in listings unless you ask to show them.
- **Access.** Dark items, items marked as not downloadable, and access-restricted items are shown with a plain note. Dark and not-downloadable files can't be downloaded. Restricted files need your own [Internet Archive credentials](configuration.md#internet-archive-credentials), which may also need the login cookies.
- **Safe downloads.** Downloads use the same protections as direct URL fetch: blocked private addresses, size limits, and no overwrite unless you choose it. Redirects must stay on HTTPS `archive.org` hosts. Your credentials follow the same host rules as before. If Internet Archive lists an MD5 or SHA-1 checksum, ResFork checks it before saving. A web page returned instead of a file is discarded.
- **Polite requests.** Requests identify ResFork as `ResFork/<version> (+https://crazyp-industries.github.io/resfork/archive-integration/)`, and are spaced at least one second apart.
- **Caching.** Search results are cached for 30 minutes and item listings for 6 hours, unless Internet Archive sends a shorter `max-age` or `no-store`. Cached entries are kept separately for anonymous use and for configured credentials, outside the share.
- **Slowing down.** If Internet Archive answers 429 or 503, ResFork pauses requests to it for the time in `Retry-After`. Without that header, it waits about a minute, then longer after each repeat, up to an hour. The pause is saved, so it survives a restart. ResFork doesn't retry a download by itself.

### Searching in the web UI

Open **Add files**, then **Search archive.org**. Enter search text and press **Search**. By default, the search covers software; choose **All media** to search everything. **Previous** and **Next** move between pages of 25 results.

Press **View files** to see an item and its files. **Show derived and metadata files** includes extra copies and metadata that are usually hidden. Press **Choose** on a file, pick an existing destination folder on the share, and press **Download to share**. **Auto-unpack** and **Auto-fix** are off unless you turn them on.

If the destination already has a file with that name, ResFork stops and asks you to keep it, use another name, or replace it. The page shows an indeterminate progress bar while the server downloads and checks the file.

The page shows whether the server has Internet Archive credentials, but it never receives the keys. In read-only mode, you can search and view items, but you can't download files to the share.

## Planned archive integration

The following behavior is planned for a future release:

- **Permission first.** Support for an archive site will be added only with that site's OK. ResFork will use an API if the site prefers one.
- **User-started searches.** Searches will go out only when a user searches. Results will be cached, and requests will be rate limited.
- **Clear identification.** Requests will send a clear ResFork User-Agent.
- **Each user's own permissions.** Downloads will follow the permissions of each user's own account on that site. When a user is signed out, the site's default limits will apply.
- **Credit.** Every file will link back to its original listing on the site.
- **Backing off.** ResFork will back off when a site asks it to.

The local [Type/Creator catalog](catalog.md) remains available for offline searches.

## Additional public archive connectors

Starting with v0.9.0, ResFork also includes six optional connectors that are **off by default**:

- **Info-Mac Archive** (`info-mac`): turns on with `archive_info_mac_enabled: true` (or `--archive-info-mac-enabled`). Uses an HTTPS mirror (default `https://ftp.nluug.nl/pub/pub/infomac/`, override with `archive_info_mac_mirror`). Searches locally against the cached `help/all-files.txt` index (or `category:query` against `00<category>-abstracts.txt`), browses folders, and downloads files (mostly BinHex `.hqx`) spaced at least 2 seconds apart.
- **Asimov Apple II Archive** (`asimov`): turns on with `archive_asimov_enabled: true` (or `--archive-asimov-enabled`). Uses an HTTPS mirror (default `https://mirrors.apple2.org.za/ftp.apple.asimov.net/`, override with `archive_asimov_mirror`). Searches locally against the cached `site_index.txt` index, browses folders, and downloads disk images spaced at least 2 seconds apart. ShrinkIt (`.shk`, `.sdk`, `.bxy`) files are kept as-is.
- **Hotline** (`hotline`): turns on with `archive_hotline_enabled: true` (or `--archive-hotline-enabled`). Clean-room MIT Go client for Hotline v1 servers and trackers. Configure servers with `archive_hotline_servers` (`[name=]host[:port]`), optional trackers with `archive_hotline_trackers`, and optional per-server credentials in `archive_site_credentials_file` (outside the share). Supports folder browsing, single-file downloads, and whole-folder downloads while preserving Classic Mac data forks, resource forks, Type/Creator codes, and Finder flags.
- **Macintosh Garden** (`macintosh-garden`): turns on with `archive_macintosh_garden_enabled: true` (or `--archive-macintosh-garden-enabled`). See [Macintosh Garden FTP mirror](#macintosh-garden-ftp-mirror).
- **Apple II Documentation Project** (`apple2-docs`): turns on with `archive_apple2_docs_enabled: true` (or `--archive-apple2-docs-enabled`). Uses the same HTTPS mirror as Asimov (default `https://mirrors.apple2.org.za/Apple%20II%20Documentation%20Project/`, override with `archive_apple2_docs_mirror`). See [Apple II Documentation Project](#apple-ii-documentation-project).
- **Apple II Diskware** (`apple2-diskware`): turns on with `archive_apple2_diskware_enabled: true` (or `--archive-apple2-diskware-enabled`). Uses the same HTTPS mirror as Asimov. See [Apple II Diskware](#apple-ii-diskware).

## Macintosh Garden FTP mirror

The Macintosh Garden connector (`macintosh-garden`) is **off by default**. It uses only the public FTP mirror `ftp.macintosh.garden:21`, with the mirror's published login `mirror` / `mirror`. It never contacts the Macintosh Garden website.

- The first search lists the FTP root and its top-level category folders (`apps`, `games`, and `manuals`) in one FTP session and caches the index for 6 hours. Searches match every word of the query against filenames and paths locally in that cache.
- Browsing an uncached folder lists just that folder and caches its listing for 6 hours.
- Downloads save the original file as served by the mirror. Each FTP connection is sequential (one at a time), and FTP sessions are at least 5 seconds apart.
- FTP has no User-Agent or robots.txt. The connector uses binary transfer and does not fall back to HTTP.

```sh
resfork archive search --connector macintosh-garden --config resfork.yaml "macpaint"
resfork archive files --connector macintosh-garden --config resfork.yaml "manuals"
resfork archive download --connector macintosh-garden --config resfork.yaml --dir ./incoming "manuals/example.txt" "manuals/example.txt"
```

## Apple II Documentation Project

The Apple II Documentation Project connector (`apple2-docs`) is **off by default**. It reads the public manuals, service guides, tech notes, and brochures in the `Apple II Documentation Project` folder on `https://mirrors.apple2.org.za/`.

- **robots.txt.** Before its first request to the mirror, ResFork reads `/robots.txt` (cached for a day) and refuses any path that robots.txt disallows for `ResFork` or for `*`.
- **Browsing.** `GET /api/archive/apple2-docs/item?id=` lists a folder from the mirror's directory listing. Folder listings are cached for 24 hours.
- **Searching.** Search runs locally over a recursive file list. ResFork fetches the project's own `index.txt` once and caches it for 24 hours. If `index.txt` is missing, it walks the folders one request at a time and caches the result. Every word in the query must appear in the path.
- **Politeness.** Requests go one at a time, at least 2 seconds apart, with the `ResFork/<version>` User-Agent, and ResFork backs off if the mirror answers 429, 503, or 403.
- **Downloads.** Files are saved exactly as the mirror serves them. PDFs and other documentation are never unpacked, even if `unpack` is true.

### Matching manuals

When the connector is on, `GET /api/archive/apple2-docs/suggest?path=<file on the share>` suggests up to 5 documentation files for an Apple II disk image. ResFork treats `.po`, `.do`, `.2mg`, `.nib`, and `.woz` files as Apple II disks, and `.dsk` or `.shk` files as Apple II disks when they don't contain a Mac file system. It reads the volume name and the file names from ProDOS volumes, in ProDOS or DOS sector order, including 2IMG (`.2mg`) wrappers. It then compares those names, plus the file's own name, with the documentation paths.

Names are compared after lowercasing, splitting on punctuation, and dropping common words such as "the", "disk", "manual", and "apple". Words also match when one is a prefix of the other or they differ by a small typo. Only PDFs and text documents (`.txt`, `.html`, `.htm`, `.rtf`) are suggested. In any `Software` folder, including nested ones, only PDF and TXT manuals are suggested; disk images, archives, program files and other formats are skipped. DOS 3.3 disks have no volume name, so they are matched by file name. Nibble (`.nib`), WOZ, and ShrinkIt (`.shk`) files are matched by file name only.

Each suggestion contains a strict BookletVault version 1 record in `record`, with `source` set to `apple2_docs`, alongside ResFork's `score`, `matched_on`, `path` and `folder` fields. See [API](api.md#get-apiarchiveapple2-docssuggest). The file details page marks these manuals as **Rights unclear**.

The web UI file details page shows **Matching Apple II manuals** for these files, with a **Download to share** button that saves the manual next to the disk image. When the connector is off, the endpoint returns 403, the page shows nothing, and ResFork makes no request to the mirror.

## Apple II Diskware

The Apple II Diskware connector (`apple2-diskware`) is **off by default**. It browses the disk images in the `Apple II Diskware` folder on `https://mirrors.apple2.org.za/`. The default collection has four folders: `DOS`, `Manzanita Software Systems`, `Pascal`, and `ProDOS`. It has its own switch, independent of the Apple II Documentation Project.

- **robots.txt.** ResFork reads `/robots.txt` (cached for a day) before contacting the mirror and checks the collection root, each parent folder, and the requested folder or file. Search skips folders that robots.txt disallows. If robots.txt can't be read for a reason other than being missing, the request stops.
- **Browsing.** `GET /api/archive/apple2-diskware/item?id=` lists a folder. Folder listings are cached for 24 hours, unless the mirror asks for a shorter cache time.
- **Searching.** The default Diskware collection doesn't publish `index.txt`, so the first search reads its folder listings and caches the combined list for 24 hours. If a configured mirror provides a plain-text `index.txt`, ResFork uses that instead. Every word in the query must appear in the path. The search stops after 3,000 folders or 12 levels; a partial list is marked `partial` and cached for 5 minutes.
- **Politeness.** Requests go one at a time, at least 2 seconds apart, including redirects. A download keeps its request slot until the whole transfer finishes. The Apple II Diskware and Apple II Documentation Project connectors share this limit when they use the same host. If the mirror answers 429, 503, or 403, ResFork backs off.
- **Downloads.** DSK, PO, DO, 2MG, NIB, WOZ, ShrinkIt (SHK), and other files are saved exactly as the mirror serves them. Nothing is unpacked automatically, and this connector also saves the original file if `unpack` is requested. Once saved, the file is available to ResFork's normal disk image and file inspection features. Redirects must stay within the configured collection on the same HTTPS host and port.
- **Matching manuals.** If the Apple II Documentation Project connector is also on, a disk download returns `manuals_url`. The web UI shows **Find matching manuals**, which opens the saved disk's details and its matching manuals.

The mirror is public, but ResFork found no license notice for this collection. It contains Apple system software and commercial software such as Manzanita Software Systems' The Business Accountant. The public listing and robots.txt don't grant permission to redistribute that software. Credit the mirror and the original rights holders, and check the rights before downloading or sharing a disk. ResFork hosts none of these files and downloads only the files a user chooses.

In the web UI, open **Add files**, then **Search archive.org**, and choose **Apple II Diskware** under **Archive source**.

# Archive integration

!!! warning "Planned, not shipped"
    Built-in archive search and archive account sign-in are **planned**. ResFork v0.5.0 doesn't include them.

## Available today: direct URL fetch

Today, ResFork can download one file from an HTTP or HTTPS URL that the user supplies. Use [`resfork fetch`](cli.md#fetch), [`POST /api/fetch`](api.md#post-apifetch), or **Fetch URL** in the web UI.

```sh
resfork fetch --dir /srv/mac/incoming --unpack https://example.com/game.sit
```

- The download happens only when a user sends a fetch request. ResFork doesn't search or crawl websites.
- The request identifies itself with the User-Agent `ResFork/<version>`, for example `ResFork/0.5.0`.
- The server sends no site account credentials and doesn't keep cookies for later requests.
- The file is saved through a temporary file and then renamed into place. An existing file is kept unless the user chooses to overwrite it.
- The default size limit is 512 MiB. Connecting times out after 30 seconds, and the whole download after 10 minutes. ResFork stops after 10 redirects.
- Loopback, private, link-local, unique-local, carrier-grade NAT, multicast, and unspecified addresses are blocked, including when a redirect leads to one. Only the server administrator can allow them with `--allow-private-fetch`.
- A non-success HTTP response ends the download with an error.
- The result includes the original URL and the final URL after redirects.

## Planned archive integration

The following behavior is planned for a future release:

- **Permission first.** Support for an archive site will be added only with that site's OK. ResFork will use an API if the site prefers one.
- **User-started searches.** Searches will go out only when a user searches. Results will be cached, and requests will be rate limited.
- **Clear identification.** Requests will send a clear ResFork User-Agent.
- **Each user's own permissions.** Downloads will follow the permissions of each user's own account on that site. When a user is signed out, the site's default limits will apply.
- **Credit.** Every file will link back to its original listing on the site.
- **Backing off.** ResFork will back off when a site asks it to.

Until then, the local [Type/Creator catalog](catalog.md) is the only search built into ResFork.

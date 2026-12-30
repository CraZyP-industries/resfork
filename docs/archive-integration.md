# Archive integration

!!! note "Archive search is planned"
    Built-in archive search is **planned**. The Internet Archive account credentials described below are available starting with ResFork v0.6.0.

## Available today: direct URL fetch

Today, ResFork can download one file from an HTTP or HTTPS URL that the user supplies. Use [`resfork fetch`](cli.md#fetch), [`POST /api/fetch`](api.md#post-apifetch), or **Fetch URL** in the web UI.

```sh
resfork fetch --dir /srv/mac/incoming --unpack https://example.com/game.sit
```

- The download happens only when a user sends a fetch request. ResFork doesn't search or crawl websites.
- The request identifies itself with the User-Agent `ResFork/<version>`, for example `ResFork/0.6.0`.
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

## Planned archive integration

The following behavior is planned for a future release:

- **Permission first.** Support for an archive site will be added only with that site's OK. ResFork will use an API if the site prefers one.
- **User-started searches.** Searches will go out only when a user searches. Results will be cached, and requests will be rate limited.
- **Clear identification.** Requests will send a clear ResFork User-Agent.
- **Each user's own permissions.** Downloads will follow the permissions of each user's own account on that site. When a user is signed out, the site's default limits will apply.
- **Credit.** Every file will link back to its original listing on the site.
- **Backing off.** ResFork will back off when a site asks it to.

Until then, the local [Type/Creator catalog](catalog.md) is the only search built into ResFork.

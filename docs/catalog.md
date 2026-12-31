# Catalog lookup

ResFork embeds a catalog of 18,984 Classic Mac OS Type/Creator entries. Searching it works offline and doesn't change any files. The catalog is separate from the [detection rules](type-creator.md).

```sh
resfork lookup Marathon
resfork lookup --creator BOBO
resfork lookup --type 'SIT!'
resfork lookup --ext cwk
resfork lookup --group games --limit 10
resfork lookup --type pdf --ignore-case
resfork lookup --creator CARO --json
```

| Filter | Matching |
|---|---|
| `--type`, `--creator` | Exact code, case-sensitive unless you add `--ignore-case`. Spaces count, as in `'PDF '`. |
| `--ext` | Extension, with or without the leading dot, ignoring case |
| `--group`, `--category` | Case-insensitive substring of the group or category |
| `--query` or plain words | Case-insensitive substring of Type, Creator, app, publisher, description, or extensions |
| `--limit` | Number of results. Default 25; `0` shows all matches |

You need at least one filter. When you give several, every filter must match.

JSON output contains `total_matches`, `returned`, and `entries`. An entry can include `type`, `creator`, `extensions`, `magic`, `category`, `group`, `app`, `publisher`, `description`, `name`, `source`, `note`, and `flags`.

The web UI page **More**, **Look up Type/Creator codes** (formerly the Lookup tab) lets you copy a result as `TYPE/CREA` or send it to the open file with **Use for open file**. Other programs can use [`GET /api/lookup`](api.md#get-apilookup), which defaults to 50 results and returns at most 500.

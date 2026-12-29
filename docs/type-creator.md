# Type/Creator detection

`resfork fix-tc`, the watcher with `--auto-fix-tc`, and `resfork fetch --fix` use the same detection rules. The first match wins.

## Detection order

1. Custom magic rules from `--rules`.
2. Default magic rules from the [embedded default rules](type-creator-rules.md).
3. Original built-in magic rules.
4. Custom extension rules from `--rules`.
5. Default extension rules.
6. Original built-in extension rules.

All magic rules run before any extension rule. So a default magic rule wins over a custom extension rule. Within each group, earlier rules win. Magic rules look only at the data fork and are skipped for an empty data fork. Extensions match the last extension in the file name, ignoring case.

By default, `fix-tc` fills only missing codes and keeps whichever half is already set. Use `--force` to replace both.

## Custom rules

```json
{
  "rules": [
    {"name": "My archive", "magic": "MYAR", "offset": 0, "type": "MYAR", "creator": "MINE"},
    {"name": "Hex magic", "magic_hex": "00 05 16 00", "type": "TEXT", "creator": "pdos"},
    {"extensions": [".xyz"], "type": "XYZ ", "creator": "XYZ "}
  ]
}
```

A bare JSON array also works.

| Field | Meaning |
|---|---|
| `name` | Optional name shown in results |
| `magic` | Literal bytes to match |
| `magic_hex` | Magic bytes in hexadecimal; spaces are allowed. Wins if both `magic` and `magic_hex` are set |
| `offset` | Byte offset of the magic in the data fork; default 0 |
| `extensions` | Extensions including the leading dot, such as `.xyz` |
| `type` | Required four-byte Type code |
| `creator` | Required four-byte Creator code |

Each rule needs `magic`, `magic_hex`, or `extensions`. A rule with magic is treated only as a magic rule.

Use a custom file with `resfork fix-tc --rules my-rules.json ...` or `resfork serve --rules my-rules.json ...`.

## Original built-in fallback rules

These run after the default rules of the same kind.

| Format | Magic | Extensions | Type | Creator |
|---|---|---|---|---|
| StuffIt 5 | `StuffIt (c)1997-` | — | `SITD` | `SIT!` |
| StuffIt | `SIT!`, `ST46`, `ST50`, `ST60`, `ST65`, or `STin`/`STi2`–`STi4`, plus `rLau` at offset 10 | See below | `SIT!` | `SIT!` |
| BinHex 4.0 | BinHex banner in the first 1024 bytes | `.hqx` | `TEXT` | `BNHQ` |
| AppleSingle | `00 05 16 00` | — | `TEXT` | `pdos` |
| AppleDouble | `00 05 16 07` | — | `TEXT` | `pdos` |
| MacBinary | MacBinary header | — | `BINA` | `mBIN` |
| MacBinary by extension | — | `.bin` | `BINA` | `hDmp` |
| Disk Copy 4.2 | Disk Copy header | `.image`, `.dc42` | `dImg` | `dCpy` |
| UDIF | `koly` trailer (512 bytes from the end) or `koly` at the start | `.smi`, `.dmg` | `rohd` | `ddsk` |
| HFS, HFS+, HFSX | `BD`, `H+`, or `HX` at offset 1024 or 1536 | `.img`, `.dsk`, `.hfv` | `dImg` | `ddsk` |
| PDF | `%PDF-` | `.pdf` | `PDF ` | `CARO` |
| PNG | PNG signature | `.png` | `PNGf` | `ogle` |
| GIF | `GIF87a`, `GIF89a` | `.gif` | `GIFf` | `ogle` |
| JPEG | `FF D8 FF` | `.jpg`, `.jpeg` | `JPEG` | `ogle` |
| TIFF | `II*` or `MM` TIFF header | `.tif`, `.tiff` | `TIFF` | `ogle` |
| AIFF | `FORM` with `AIFF` or `AIFC` at offset 8 | `.aif`, `.aiff` | `AIFF` | `TVOD` |
| QuickTime | `moov`, `mdat`, `wide`, `free`, `skip`, or `pnot` at offset 4 | `.mov`, `.qt` | `MooV` | `TVOD` |
| RTF | `{\rtf` | `.rtf` | `RTF ` | `MSWD` |
| HyperCard | `STAK` | `.stack` | `STAK` | `WILD` |
| PostScript | `%!` | `.ps`, `.eps` | `TEXT` | `vgrd` |
| OpenType | `OTTO` | — | `sfnt` | `DMOV` |
| StuffIt archive | — | `.sit` | `SIT!` | `SIT!` |
| StuffIt X | — | `.sitx` | `SITX` | `SIT!` |
| Self-extracting archive | — | `.sea` | `APPL` | `aust` |
| Compact Pro | — | `.cpt` | `PACT` | `CPCT` |
| Toast | — | `.toast` | `CDr3` | `CDr3` |
| ISO | — | `.iso` | `ROHD` | `CDr3` |
| Plain text | — | `.txt`, `.text`, `.doc` | `TEXT` | `ttxt` |
| PICT | — | `.pct`, `.pict` | `PICT` | `ttxt` |
| PostScript font | — | `.pfb`, `.pfa`, `.lwfn` | `LWFN` | `TYP1` |
| TrueType font | — | `.ttf` | `tfil` | `DMOV` |
| Font suitcase | — | `.suit`, `.dfont` | `FFIL` | `DMOV` |
| ResEdit resource file | — | `.rsrc` | `rsrc` | `RSED` |

This combined table shows corresponding codes. The exact order is in [the source](https://github.com/CraZyP-industries/resfork/blob/main/internal/typecreator/typecreator.go).

## Sources

The default rules and the [catalog](catalog.md) were compiled from:

- The Type/Creator Database by Ilan Szekely, including the revived Type/Creator Database spreadsheet linked from Macintosh Garden, and TCDB 2003.8.
- PC Exchange Mappings v1.1 (Ilan Szekely, 1998).
- Netatalk `config/extmap.conf`.
- `file(1)` magic sources (`Magdir/macintosh`, `Magdir/apple`) and The Unarchiver format specs.
- ResFork's own original built-in rules.

Each extension maps to one typical Type/Creator pair. Other apps may use different codes for the same extension.

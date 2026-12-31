# Clean-Room Note: Hotline Client (internal/hotline)

This package implements a Hotline client (protocol version 1, transactions,
tracker listing, and FILP flattened file transfers) from scratch under the
MIT License.

## Sources consulted

Only public protocol documentation and MIT-licensed references were used:

1. **Hotline Client Protocol** and **Hotline Tracker Protocol** wiki pages in
   `mierau/hotline` (MIT License, Copyright Dustin Mierau).
2. Public Hotline 1.2.3–1.9 protocol reference tables (transaction IDs, field
   IDs, `TRTP` / `HTXF` / `HTRK` / `FILP` wire layouts).
3. Local interoperability testing against `jhalter/mobius` (MIT License,
   Copyright Jeff Halter), run as a black-box test server.

No GPL, LGPL, or proprietary Hotline client code was read or copied.

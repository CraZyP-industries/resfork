#!/usr/bin/env bash
set -euo pipefail

DIR="$(cd "$(dirname "$0")" && pwd)"
ROOT="$(cd "$DIR/../.." && pwd)"

AS="${M68K_AS:-m68k-linux-gnu-as}"
OBJCOPY="${M68K_OBJCOPY:-m68k-linux-gnu-objcopy}"

"$AS" -m68000 --register-prefix-optional -o "$DIR/scsi68k.o" "$DIR/scsi68k.s"
"$OBJCOPY" -O binary "$DIR/scsi68k.o" "$DIR/scsi68k.bin"
rm -f "$DIR/scsi68k.o"

# Keep the embedded Go copy in sync.
cp "$DIR/scsi68k.bin" "$ROOT/internal/hfs/scsi68k.bin"

ls -l "$DIR/scsi68k.bin"

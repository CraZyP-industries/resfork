# Clean-Room Statement — ResFork 68k SCSI Disk Driver

This directory (`drivers/scsi68k/`) contains an original, clean-room 68000
Macintosh SCSI disk driver written from scratch for ResFork under the MIT
license.

## Clean-Room Declaration

- **No Apple driver code was viewed, downloaded, disassembled, or copied.**
  No `Apple_Driver`, `Apple_Driver43`, `Apple_Driver_ATA`, or any other
  Apple binary or decompilation was inspected during the design or
  implementation of this driver.
- **No proprietary third-party driver code was viewed or copied** (no FWB
  Hard Disk ToolKit, Lido, Silverlining, LaCie, etc.).
- Every instruction, constant, data structure offset, and trap sequence in
  `scsi68k.s` was written solely from the public specifications listed below.

## Public Documentation Referenced

1. **Inside Macintosh: Devices** (Apple Computer, Inc., 1994 — archived at
   `developer.apple.com/library/archive/documentation/mac/Devices/`):
   - Chapter 1 (*Device Manager*): `DRVR` header layout, `DCtlEntry` (`DCE`)
     fields, `ParamBlockRec` / `IOParam` / `CntrlParam` offsets, `Control`
     and `Status` `csCode` conventions, `jIODone` (`$08FC`),
     `_DrvrInstallRsrvMem` (`$A43D`).
   - Chapter 3 (*SCSI Manager*): `Block0` Driver Descriptor Record,
     `Partition` Map Entry Record, `_SCSIDispatch` (`$A815`) routine
     selectors (`SCSIGet` through `SCSIStat`), and Transfer Instruction
     Block (TIB) opcodes (`scInc`, `scStop`).
   - Chapter 4 (*SCSI Manager 4.3* — "Writing a SCSI Device Driver",
     `Devices-154.html`): Start Manager boot protocol (`JSR` to offset 0
     with `D5` = SCSI ID 0..6, reserved SCSI Unit Table entries 32..38).
2. **Inside Macintosh: Files** (Apple Computer, Inc., 1992):
   - Chapter 2 (*File Manager*): `DrvQEl` structure and 4-byte flags prefix,
     `_AddDrive` (`$A04E`), and Classic HFS `BootBlkHdr` (`bbID`,
     `bbVersion`).
3. **Inside Macintosh: Memory** (Apple Computer, Inc., 1992):
   - Chapter 1 (*Memory Manager*): `_NewPtrSysClear` (`$A71E`),
     `_BlockMove` (`$A02E`).
4. **Inside Macintosh: Operating System Utilities** (Apple Computer, Inc.,
   1994): Low-memory globals `UTableBase` (`$011C`), `DrvQHdr` (`$0308`),
   and `jIODone` (`$08FC`).
5. **Apple Technical Note DV12 — "Our Checksum Bounced"** (Jim Reekes, 1989;
   revised by Quinn "The Eskimo!", 1998): `pmBootCksum` 16-bit rotate-left-1
   and add checksum algorithm.
6. **ANSI X3.131-1994 (SCSI-2)**: Standard 10-byte `READ(10)` (`$28`) and
   `WRITE(10)` (`$2A`) CDB layouts.

## Scope & Status

- **Experimental**: Built and verified by assembling with `m68k-linux-gnu-as`
  (`-m68000`), verifying instruction encoding, alignment, DRVR header offsets,
  and APM checksums. Not yet boot-tested on real 68k Macintosh hardware with a
  genuine Mac OS System Folder.
- **Supported**: Classic 68k Macs (Mac Plus through Quadra) using the original
  SCSI Manager (`_SCSIDispatch`), single `Apple_HFS` partition, synchronous
  512-byte block read/write via `READ(10)` / `WRITE(10)`.
- **Not included**: PowerPC / SCSI Manager 4.3 (`Apple_Driver43`) entry point,
  asynchronous I/O, multiple HFS partitions per drive, removable media.
- Users who prefer an existing driver can always supply one with `--driver <path>`.

## Rebuilding

```bash
./drivers/scsi68k/build.sh
```

Requires `binutils-m68k-linux-gnu` (`m68k-linux-gnu-as` and
`m68k-linux-gnu-objcopy`).

# Clean-Room Statement — ResFork 68k & PowerPC SCSI Disk Driver

This directory (`drivers/scsi68k/`) contains an original, clean-room 68000
Macintosh SCSI disk driver with dual classic 68k and SCSI Manager 4.3
(PowerPC / Quadra AV) entry points, written from scratch for ResFork under
the MIT license.

## Clean-Room Declaration

- **No Apple driver code was viewed, downloaded, disassembled, or copied.**
  No `Apple_Driver`, `Apple_Driver43`, `Apple_Driver_ATA`, or any other
  Apple binary or decompilation was inspected during the design or
  implementation of this driver.
- **No proprietary or non-MIT third-party driver code was viewed or copied**
  (no FWB Hard Disk ToolKit, Lido, Silverlining, LaCie, or GPL drivers).
- Every instruction, constant, data structure offset, and trap sequence in
  `scsi68k.s` was written solely from the public specifications listed below.

## Public Documentation Referenced

1. **Inside Macintosh: Devices** (Apple Computer, Inc., 1994 — archived at
   `developer.apple.com/library/archive/documentation/mac/Devices/`):
   - Chapter 1 (*Device Manager*, `Devices-20.html`): `DRVR` header layout,
     `AuxDCE` (`DCtlEntry`) fields including `dCtlSlot` (+40), `dCtlSlotId`
     (+41), and `dCtlExtDev` (+50), `ParamBlockRec` / `IOParam` /
     `CntrlParam` offsets, `Control` and `Status` `csCode` conventions,
     `jIODone` (`$08FC`), `UnitNtryCnt` (`$01D2`), `_DrvrInstallRsrvMem`
     (`$A43D`).
   - Chapter 3 (*SCSI Manager*, `Devices-121.html`): `Block0` Driver
     Descriptor Record, `Partition` Map Entry Record, `_SCSIDispatch`
     (`$A815`) routine selectors (`SCSIGet` through `SCSIStat`), and Transfer
     Instruction Block (TIB) opcodes (`scInc`, `scStop`).
   - Chapter 4 (*SCSI Manager 4.3* — "Writing a SCSI Device Driver",
     `Devices-154.html`; Data Structures & Summary, `Devices-159.html` through
     `Devices-202.html`):
     - Dual Start Manager boot protocol: offset 0 classic entry (`D5.W` = SCSI
       ID 0..6) and offset 8 SCSI Manager 4.3 entry (`D5.L` = `DeviceIdent`).
     - `Apple_Driver43` partition type compatibility with older 68k Start
       Managers that match only the first 12 characters (`"Apple_Driver"`).
     - Virtual-bus Unit Table entries 32..38 and dynamic allocation above 38
       for non-virtual buses / wide targets / LUNs.
     - `_SCSIAtomic` (`$A089`) trap with selector `$0001` (`SCSIAction`),
       `DeviceIdent`, `SCSIPBHdr`, `SCSIExecIOPB` (`0x01`),
       `SCSIBusInquiryPB` (`0x03`), and `SCSIDriverPB` /
       `SCSICreateRefNumXref` (`0x85`).
     - PRAM startup device selection via `dCtlSlot`, `dCtlSlotId`, and
       `dCtlExtDev` (`(targetID << 3) | (LUN & 7)`).
2. **Inside Macintosh: Files** (Apple Computer, Inc., 1992):
   - Chapter 2 (*File Manager*): `DrvQEl` structure and 4-byte flags prefix,
     `_AddDrive` (`$A04E`), and Classic HFS `BootBlkHdr` (`bbID`,
     `bbVersion`).
3. **Inside Macintosh: Memory** (Apple Computer, Inc., 1992):
   - Chapter 1 (*Memory Manager*): `_NewPtrSysClear` (`$A71E`),
     `_BlockMove` (`$A02E`).
4. **Inside Macintosh: Operating System Utilities** (Apple Computer, Inc.,
   1994): Low-memory globals `UTableBase` (`$011C`), `UnitNtryCnt`
   (`$01D2`), `DrvQHdr` (`$0308`), and `jIODone` (`$08FC`).
5. **Apple Technical Note DV12 — "Our Checksum Bounced"** (Jim Reekes, 1989;
   revised by Quinn "The Eskimo!", 1998): `pmBootCksum` 16-bit rotate-left-1
   and add checksum algorithm.
6. **Apple Technical Note TN1150 — "HFS Plus Volume Format"**:
   `HFSPlusVolumeHeader` `finderInfo[0..7]` layout for blessed System Folder
   (`finderInfo[0]`, `finderInfo[3]`) and startup / `tbxi` bootfile CNID
   (`finderInfo[1]`).
7. **Designing PCI Cards and Drivers for Power Macintosh** (Apple Computer,
   Inc., 1999 — `PCI_BOOK.36.html`, *NewWorld Boot Process*) and **iMac
   Developer Note** (*Toolbox Image File Contents*): Open Firmware New World
   boot discovery via the blessed folder and Finder file type `'tbxi'`
   (`Mac OS ROM`).
8. **ANSI X3.131-1994 (SCSI-2)**: Standard 10-byte `READ(10)` (`$28`) and
   `WRITE(10)` (`$2A`) CDB layouts.

## Scope & Status

- **Supported**:
  - Classic 68k Macs (Mac Plus through Quadra) via the original SCSI Manager
    (`_SCSIDispatch`, offset 0 entry). Boot-tested to the Finder with System
    7.5 in QEMU `-M q800`.
  - Old World & New World PowerPC Macs and Quadra AV models via SCSI Manager
    4.3 (`_SCSIAtomic`, offset 8 entry, `Apple_Driver43` partition).
  - New World PowerPC Macs (and QEMU `-M mac99`) via Open Firmware HFS+
    `finderInfo` blessing and `'tbxi'` (`Mac OS ROM`) discovery.
  - Single `Apple_HFS` partition, synchronous 512-byte block read/write via
    `READ(10)` / `WRITE(10)`.
- **Not included**: Clean-room `Apple_Driver_ATA` (IDE/ATA Manager driver for
  Old World IDE Macs), asynchronous I/O, multiple HFS partitions per drive,
  removable media.
- Users who prefer an existing driver can always supply one with `--driver <path>`.

## Rebuilding

```bash
./drivers/scsi68k/build.sh
```

Requires `binutils-m68k-linux-gnu` (`m68k-linux-gnu-as` and
`m68k-linux-gnu-objcopy`).

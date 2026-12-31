| ============================================================================
| ResFork Clean-Room 68k Macintosh SCSI Disk Driver (scsi68k.s)
| License: MIT (see repository LICENSE)
|
| Written from scratch using ONLY public Apple documentation (Inside
| Macintosh: Devices, Files, Memory, Operating System Utilities; Apple Tech
| Note DV12). See CLEAN-ROOM.md for the complete list of references.
|
| Scope:
|   - Classic 68k Macintosh SCSI Manager (_SCSIDispatch, $A815)
|   - Apple Partition Map (APM) single Apple_HFS partition discovery
|   - Synchronous block Read / Write via SCSI-2 READ(10) ($28) / WRITE(10) ($2A)
|   - Minimal Device Manager Control & Status support (KillIO, Verify, Format,
|     Eject, DriveIcon, MediaIcon, DriveInfo, DriveStatus)
|   - Position-independent 68000 code (no 68020+ instructions)
|   - Experimental: intended for classic 68k Macs and SCSI emulators
|     (BlueSCSI / ZuluSCSI). PowerPC / SCSI Manager 4.3 is not included.
| ============================================================================

        .text
        .even

| --- Low-memory globals (Inside Macintosh: OS Utilities & Devices) ----------
        .equ UTableBase,        0x011C  | Ptr to Unit Table (array of DCE handles)
        .equ DrvQHdr,           0x0308  | Drive queue header (qHead at +2 = 0x030A)
        .equ DrvQHead,          0x030A
        .equ jIODone,           0x08FC  | Jump vector to IODone

| --- Toolbox / OS trap words ------------------------------------------------
        .equ _BlockMove,        0xA02E
        .equ _AddDrive,         0xA04E
        .equ _DrvrInstallRsrv,  0xA43D
        .equ _NewPtrSysClear,   0xA71E
        .equ _SCSIDispatch,     0xA815

| --- SCSI Manager selectors (Inside Macintosh: Devices, Ch. 3) --------------
        .equ selSCSIGet,        1
        .equ selSCSISelect,     2
        .equ selSCSICmd,        3
        .equ selSCSIComplete,   4
        .equ selSCSIRead,       5
        .equ selSCSIWrite,      6

| --- SCSI TIB opcodes -------------------------------------------------------
        .equ tibScInc,          1
        .equ tibScStop,         7

| --- Device Manager / DCE offsets -------------------------------------------
        .equ dCtlDriver,        0
        .equ dCtlFlags,         4
        .equ dCtlStorage,       20
        .equ dCtlRefNum,        24

        .equ dNeedLockBit,      14
        .equ dOpenedMask,       0x0020
        .equ drvrFlagsVal,      0x4F00  | Read|Write|Ctl|Stat|NeedLock (dRAMBased=0)

| --- ParamBlockRec / IOParam / CntrlParam offsets ---------------------------
        .equ ioTrap,            6
        .equ ioResult,          16
        .equ ioVRefNum,         22
        .equ ioRefNum,          24
        .equ csCode,            26
        .equ csParam,           28
        .equ ioBuffer,          32
        .equ ioReqCount,        36
        .equ ioActCount,        40
        .equ ioPosOffset,       46

        .equ noQueueBitHi,      1       | bit 9 of ioTrap word = bit 1 of ioTrap high byte
        .equ trapReadLo,        2       | _Read ($A002) low byte
        .equ trapWriteLo,       3       | _Write ($A003) low byte

| --- Error codes ------------------------------------------------------------
        .equ noErr,             0
        .equ controlErr,        -17
        .equ statusErr,         -18
        .equ readErr,           -19
        .equ writErr,           -20
        .equ ioErr,             -36
        .equ paramErr,          -50

| --- Private storage layout (pointed to by dCtlStorage) ---------------------
        .equ privSCSIID,        0       | word: SCSI target ID (0..6)
        .equ privDriveNum,      2       | word: Mac drive number (>= 8)
        .equ privPartStart,     4       | long: physical start LBA of Apple_HFS
        .equ privPartCount,     8       | long: block count of Apple_HFS
        .equ privQFlags,        12      | long: DrvQEl 4-byte flags prefix
        .equ privDrvQEl,        16      | 16-byte DrvQEl (qLink..dQDrvSz2)
        .equ privSize,          36

| --- APM constants ----------------------------------------------------------
        .equ pmSigVal,          0x504D  | "PM"
        .equ pmMapBlkCnt,       4
        .equ pmPyPartStart,     8
        .equ pmPartBlkCnt,      12
        .equ pmParType,         48

| ============================================================================
| Start Manager Entry Point (offset 0)
| Called via JSR by Macintosh ROM Start Manager with D5.W = SCSI ID (0..6).
| ============================================================================
_start:
        bra.w   boot_install
        .word   0, 0                    | reserved padding to offset 8

| ============================================================================
| Standard Macintosh DRVR Header (copied to System Heap on boot_install)
| ============================================================================
drvr_header:
        .word   drvrFlagsVal            | +0:  drvrFlags
        .word   0                       | +2:  drvrDelay
        .word   0                       | +4:  drvrEMask
        .word   0                       | +6:  drvrMenu
        .word   drv_open - drvr_header  | +8:  drvrOpen
        .word   drv_prime - drvr_header | +10: drvrPrime
        .word   drv_ctl - drvr_header   | +12: drvrCtl
        .word   drv_status - drvr_header| +14: drvrStatus
        .word   drv_close - drvr_header | +16: drvrClose
drvr_name:
        .byte   13                      | +18: Pascal string length
        .ascii  ".ResForkSCSI0"         | +19..31: patched with '0'..'6'
        .even

| ============================================================================
| boot_install:
|   1. Allocate resident System Heap copy of DRVR (drvr_header..drvr_end)
|   2. Install into reserved SCSI Unit Table slot (32 + scsiID)
|   3. Allocate private storage & scan APM for first Apple_HFS partition
|   4. Register drive in Drive Queue via _AddDrive
| ============================================================================
boot_install:
        movem.l %d1-%d7/%a0-%a6, -(%sp)

        andi.w  #7, %d5                 | D5.W = SCSI ID (0..6)
        cmpi.w  #7, %d5
        bge.w   boot_fail

        | Compute unit number (32 + scsiID) and refNum (-(unitNum + 1))
        move.w  %d5, %d6
        addi.w  #32, %d6                | D6.W = unitNum (32..38)
        move.w  %d6, %d7
        not.w   %d7                     | D7.W = refNum (-33..-39)

        | Allocate permanent System Heap block for resident DRVR
        move.l  #(drvr_end - drvr_header), %d0
        .word   _NewPtrSysClear
        tst.l   %d0
        bne.w   boot_fail
        movea.l %a0, %a3                | A3 = resident DRVR base pointer

        | Copy drvr_header..drvr_end into resident block
        lea     drvr_header(%pc), %a0
        movea.l %a3, %a1
        move.l  #(drvr_end - drvr_header), %d0
        .word   _BlockMove

        | Patch last char of driver name (".ResForkSCSI0") with '0' + scsiID
        move.b  %d5, %d0
        addi.b  #'0', %d0
        move.b  %d0, (drvr_name - drvr_header + 13)(%a3)

        | Allocate private storage BEFORE dereferencing the unlocked DCE handle,
        | because _NewPtrSysClear can compact the System Heap and relocate the DCE.
        moveq   #privSize, %d0
        .word   _NewPtrSysClear
        tst.l   %d0
        bne.w   boot_fail
        movea.l %a0, %a4                | A4 = drvPriv pointer
        move.w  %d5, privSCSIID(%a4)

        | Install DCE into Unit Table via _DrvrInstallRsrvMem
        move.w  %d7, %d0                | D0.W = refNum
        .word   _DrvrInstallRsrv
        tst.w   %d0
        bne.w   boot_fail

        | Fetch DCE pointer from UTableBase[unitNum] (no heap calls while A2 is live)
        movea.l UTableBase, %a0
        move.w  %d6, %d0
        lsl.w   #2, %d0                 | unitNum * 4
        movea.l 0(%a0, %d0.w), %a0      | A0 = DCE handle
        move.l  %a0, %d0
        beq.w   boot_fail
        movea.l (%a0), %a2              | A2 = DCE pointer

        | Populate all DCE fields together
        move.l  %a3, dCtlDriver(%a2)    | direct Ptr (dRAMBased = 0)
        move.w  #(drvrFlagsVal + dOpenedMask), dCtlFlags(%a2)
        move.w  %d7, dCtlRefNum(%a2)
        move.l  %a4, dCtlStorage(%a2)

        | Allocate 512-byte sector buffer on stack to scan Apple Partition Map
        lea     -512(%sp), %sp
        movea.l %sp, %a5                | A5 = 512-byte APM buffer

        | Read block 1 (first APM entry) to get pmMapBlkCnt
        move.w  %d5, %d0                | scsiID
        moveq   #1, %d1                 | LBA = 1
        moveq   #1, %d2                 | count = 1 block
        movea.l %a5, %a0                | buffer
        moveq   #0, %d3                 | 0 = read
        bsr.w   scsi_rw_blocks
        tst.w   %d0
        bne.w   boot_no_part

        cmpi.w  #pmSigVal, (%a5)
        bne.w   boot_no_part

        move.l  pmMapBlkCnt(%a5), %d4   | D4.L = number of partition entries
        beq.w   boot_no_part
        cmpi.l  #64, %d4
        ble.s   apm_cnt_ok
        moveq   #64, %d4
apm_cnt_ok:
        moveq   #1, %d3                 | D3.L = current APM block LBA (starts at 1)
        bra.s   apm_check_entry         | Block 1 is already in (A5)

apm_next_entry:
        addq.l  #1, %d3
        subq.l  #1, %d4
        beq.w   boot_no_part

        move.w  %d5, %d0                | scsiID
        move.l  %d3, %d1                | LBA
        moveq   #1, %d2                 | 1 block
        movea.l %a5, %a0                | buffer
        movem.l %d3-%d4, -(%sp)
        moveq   #0, %d3                 | 0 = read
        bsr.w   scsi_rw_blocks
        movem.l (%sp)+, %d3-%d4
        tst.w   %d0
        bne.w   boot_no_part

        cmpi.w  #pmSigVal, (%a5)
        bne.w   boot_no_part

apm_check_entry:
        | Compare pmParType(A5) with "Apple_HFS " (10 bytes)
        lea     pmParType(%a5), %a0
        lea     str_apple_hfs(%pc), %a1
        moveq   #9, %d0
apm_cmp_loop:
        cmpm.b  (%a0)+, (%a1)+
        dbne    %d0, apm_cmp_loop
        bne.s   apm_next_entry

        | Found Apple_HFS partition!
        move.l  pmPyPartStart(%a5), privPartStart(%a4)
        move.l  pmPartBlkCnt(%a5), privPartCount(%a4)

        | Find first unused drive number >= 8 by walking DrvQHdr
        moveq   #8, %d2                 | candidate drive number
find_drv_loop:
        movea.l DrvQHead, %a0
walk_q_loop:
        move.l  %a0, %d0
        beq.s   drv_num_free            | reached end of queue -> free!
        cmp.w   6(%a0), %d2             | dQDrive is at offset +6 in DrvQEl
        beq.s   drv_num_taken
        movea.l (%a0), %a0              | qLink
        bra.s   walk_q_loop
drv_num_taken:
        addq.w  #1, %d2
        bra.s   find_drv_loop

drv_num_free:
        move.w  %d2, privDriveNum(%a4)

        | Populate 4-byte flags prefix + 16-byte DrvQEl
        | Flags: writeProt=0, diskInPlace=8 (fixed), installed=1, sides=0
        move.l  #0x00080100, privQFlags(%a4)
        lea     privDrvQEl(%a4), %a0
        move.w  #1, 4(%a0)              | qType = 1 (32-bit block count)
        move.w  %d2, 6(%a0)             | dQDrive
        move.w  %d7, 8(%a0)             | dQRefNum
        clr.w   10(%a0)                 | dQFSID = 0 (HFS)
        move.l  privPartCount(%a4), %d0
        move.w  %d0, 12(%a0)            | dQDrvSz (low 16 bits)
        swap    %d0
        move.w  %d0, 14(%a0)            | dQDrvSz2 (high 16 bits)

        | Register drive with File Manager via _AddDrive
        | D0.L = (driveNum << 16) | uint16(refNum), A0 = &DrvQEl
        move.w  %d2, %d0
        swap    %d0
        move.w  %d7, %d0
        .word   _AddDrive

boot_no_part:
        lea     512(%sp), %sp           | release APM stack buffer
        moveq   #noErr, %d0
        movem.l (%sp)+, %d1-%d7/%a0-%a6
        rts

boot_fail:
        moveq   #ioErr, %d0
        movem.l (%sp)+, %d1-%d7/%a0-%a6
        rts

| ============================================================================
| Driver Open & Close (minimal, always succeed)
| ============================================================================
drv_open:
drv_close:
        moveq   #noErr, %d0
        rts

| ============================================================================
| Driver Prime (Read / Write)
| Input: A0 = IOParam*, A1 = DCE*
| ============================================================================
drv_prime:
        movem.l %d1-%d7/%a0-%a5, -(%sp)
        movea.l %a0, %a3                | A3 = IOParam*
        movea.l %a1, %a2                | A2 = DCE*
        movea.l dCtlStorage(%a2), %a4   | A4 = drvPriv*

        clr.l   ioActCount(%a3)

        | Extract byte offset & byte count; convert to 512-byte blocks
        move.l  ioPosOffset(%a3), %d1
        move.l  ioReqCount(%a3), %d2
        beq.s   prime_done_ok

        | Require 512-byte alignment
        move.l  %d1, %d0
        or.l    %d2, %d0
        andi.w  #0x01FF, %d0
        bne.s   prime_param_err

        moveq   #9, %d0
        lsr.l   %d0, %d1                | D1 = relative start block
        lsr.l   %d0, %d2                | D2 = total blocks to transfer

        | Bounds check against partition size
        move.l  %d1, %d0
        add.l   %d2, %d0
        cmp.l   privPartCount(%a4), %d0
        bhi.s   prime_param_err

        add.l   privPartStart(%a4), %d1 | D1 = physical start LBA
        movea.l ioBuffer(%a3), %a5      | A5 = caller buffer pointer

        | Determine Read (0) vs Write (1) from ioTrap low byte
        moveq   #0, %d3
        cmpi.b  #trapWriteLo, ioTrap+1(%a3)
        bne.s   prime_chunk_loop
        moveq   #1, %d3

prime_chunk_loop:
        tst.l   %d2
        beq.s   prime_done_ok

        | Transfer up to 128 blocks (64 KiB) per SCSI command
        move.l  %d2, %d4
        cmpi.l  #128, %d4
        ble.s   prime_chunk_sz_ok
        move.l  #128, %d4
prime_chunk_sz_ok:
        movem.l %d1-%d4, -(%sp)
        move.w  privSCSIID(%a4), %d0    | scsiID
        move.l  %d4, %d2                | chunk block count
        movea.l %a5, %a0                | buffer
        bsr.w   scsi_rw_blocks
        movem.l (%sp)+, %d1-%d4
        tst.w   %d0
        bne.s   prime_io_err

        | Advance LBA, remaining count, buffer pointer, ioActCount, ioPosOffset
        add.l   %d4, %d1
        sub.l   %d4, %d2
        move.l  %d4, %d0
        moveq   #9, %d5
        lsl.l   %d5, %d0                | bytes transferred this chunk
        adda.l  %d0, %a5
        add.l   %d0, ioActCount(%a3)
        add.l   %d0, ioPosOffset(%a3)
        bra.s   prime_chunk_loop

prime_done_ok:
        moveq   #noErr, %d0
        bra.w   drv_exit

prime_param_err:
        moveq   #paramErr, %d0
        bra.w   drv_exit

prime_io_err:
        tst.w   %d3
        bne.s   prime_write_err
        moveq   #readErr, %d0
        bra.w   drv_exit
prime_write_err:
        moveq   #writErr, %d0
        bra.w   drv_exit

| ============================================================================
| Driver Control
| Input: A0 = CntrlParam*, A1 = DCE*
| ============================================================================
drv_ctl:
        move.w  csCode(%a0), %d0
        cmpi.w  #1, %d0                 | KillIO: return immediately (no jIODone)
        bne.s   ctl_not_kill
        moveq   #noErr, %d0
        rts

ctl_not_kill:
        movem.l %d1-%d7/%a0-%a5, -(%sp)
        movea.l %a0, %a3
        movea.l %a1, %a2

        cmpi.w  #5, %d0                 | Verify
        beq.s   ctl_ok
        cmpi.w  #6, %d0                 | Format
        beq.s   ctl_ok
        cmpi.w  #7, %d0                 | Eject (fixed disk)
        beq.s   ctl_ok
        cmpi.w  #65, %d0                | AccRun
        beq.s   ctl_ok
        cmpi.w  #21, %d0                | Physical drive icon
        beq.s   ctl_icon
        cmpi.w  #22, %d0                | Media icon
        beq.s   ctl_icon
        cmpi.w  #23, %d0                | Drive info
        beq.s   ctl_drvinfo

        moveq   #controlErr, %d0
        bra.w   drv_exit

ctl_icon:
        lea     drv_icon_data(%pc), %a0
        move.l  %a0, csParam(%a3)
        bra.s   ctl_ok

ctl_drvinfo:
        | Bit 8 = fixed/non-ejectable, low byte 1 = SCSI drive
        move.l  #0x00000101, csParam(%a3)

ctl_ok:
        moveq   #noErr, %d0
        bra.w   drv_exit

| ============================================================================
| Driver Status
| Input: A0 = CntrlParam*, A1 = DCE*
| ============================================================================
drv_status:
        movem.l %d1-%d7/%a0-%a5, -(%sp)
        movea.l %a0, %a3
        movea.l %a1, %a2
        movea.l dCtlStorage(%a2), %a4

        cmpi.w  #8, csCode(%a3)         | drvStsCode (Return Drive Status)
        bne.s   stat_err

        | Zero 22-byte DrvSts record in csParam(A3)
        lea     csParam(%a3), %a0
        moveq   #10, %d0
stat_clr:
        clr.w   (%a0)+
        dbf     %d0, stat_clr

        | Populate DrvSts fields:
        | +2: writeProt (0), +3: diskInPlace (8 = fixed), +4: installed (1), +5: sides (0)
        | +6..21: copy of 16-byte DrvQEl
        lea     csParam(%a3), %a0
        move.b  #8, 3(%a0)              | diskInPlace = 8 (fixed non-ejectable)
        move.b  #1, 4(%a0)              | installed = 1
        lea     privDrvQEl(%a4), %a1
        lea     6(%a0), %a0
        moveq   #7, %d0                 | copy 16 bytes (8 words)
stat_cp:
        move.w  (%a1)+, (%a0)+
        dbf     %d0, stat_cp

        moveq   #noErr, %d0
        bra.w   drv_exit

stat_err:
        moveq   #statusErr, %d0

| ============================================================================
| Common Driver Exit (handles both queued via jIODone and immediate calls)
| Input: D0.W = OSErr, A2 = DCE*, A3 = ParamBlockRec*
| ============================================================================
drv_exit:
        movem.l (%sp)+, %d1-%d7/%a0-%a5
        btst    #noQueueBitHi, ioTrap(%a0)
        beq.s   drv_exit_iodone
        move.w  %d0, ioResult(%a0)
        rts
drv_exit_iodone:
        move.l  jIODone, -(%sp)
        rts

| ============================================================================
| scsi_rw_blocks:
|   Synchronous SCSI-2 READ(10) / WRITE(10) via classic SCSI Manager ($A815).
|   Inputs:
|     D0.W = SCSI target ID (0..6)
|     D1.L = starting 512-byte physical LBA
|     D2.L = number of 512-byte blocks (1..128)
|     D3.W = 0 for Read, non-zero for Write
|     A0   = data buffer pointer
|   Output:
|     D0.W = 0 (noErr) or non-zero error
|   Preserves: D1-D7, A0-A6
| ============================================================================
scsi_rw_blocks:
        movem.l %d1-%d6/%a0-%a3, -(%sp)
        move.w  %d0, %d4                | D4.W = scsiID
        move.w  %d3, %d5                | D5.W = isWrite
        movea.l %a0, %a2                | A2 = buffer pointer

        | Stack frame:
        |   0..9   (10 bytes): 10-byte SCSI CDB
        |   10..11 (2 bytes):  SCSI status word
        |   12..13 (2 bytes):  SCSI message word
        |   14..33 (20 bytes): 2-entry TIB (scInc + scStop)
        lea     -36(%sp), %sp
        movea.l %sp, %a3

        | Build 10-byte CDB: READ(10) = 0x28 or WRITE(10) = 0x2A
        move.b  #0x28, 0(%a3)
        tst.w   %d5
        beq.s   cdb_op_ok
        move.b  #0x2A, 0(%a3)
cdb_op_ok:
        clr.b   1(%a3)                  | LUN 0
        move.l  %d1, 2(%a3)             | 32-bit big-endian LBA
        clr.b   6(%a3)                  | reserved
        | Note: 68000 does NOT allow odd-address word writes! Write bytes 7 and 8 safely:
        move.w  %d2, %d0
        move.b  %d0, 8(%a3)             | count low byte
        lsr.w   #8, %d0
        move.b  %d0, 7(%a3)             | count high byte
        clr.b   9(%a3)                  | control byte = 0

        | Build 2-entry TIB at 14(A3)
        move.l  %d2, %d6
        moveq   #9, %d0
        lsl.l   %d0, %d6                | D6.L = byte count = blocks * 512

        move.w  #tibScInc, 14(%a3)      | scInc
        move.l  %a2, 16(%a3)            | buffer pointer
        move.l  %d6, 20(%a3)            | byte count
        move.w  #tibScStop, 24(%a3)     | scStop
        clr.l   26(%a3)
        clr.l   30(%a3)

        | 1. SCSIGet()
        subq.l  #2, %sp
        move.w  #selSCSIGet, -(%sp)
        .word   _SCSIDispatch
        move.w  (%sp)+, %d0
        bne.s   scsi_done

        | 2. SCSISelect(scsiID)
        subq.l  #2, %sp
        move.w  %d4, -(%sp)
        move.w  #selSCSISelect, -(%sp)
        .word   _SCSIDispatch
        move.w  (%sp)+, %d0
        bne.s   scsi_done

        | 3. SCSICmd(&cdb, 10)
        subq.l  #2, %sp
        pea     0(%a3)
        move.w  #10, -(%sp)
        move.w  #selSCSICmd, -(%sp)
        .word   _SCSIDispatch
        move.w  (%sp)+, %d0
        bne.s   scsi_complete_err

        | 4. SCSIRead(&tib) or SCSIWrite(&tib)
        subq.l  #2, %sp
        pea     14(%a3)
        tst.w   %d5
        bne.s   scsi_do_write
        move.w  #selSCSIRead, -(%sp)
        bra.s   scsi_do_xfer
scsi_do_write:
        move.w  #selSCSIWrite, -(%sp)
scsi_do_xfer:
        .word   _SCSIDispatch
        move.w  (%sp)+, %d0
        move.w  %d0, %d6                | save transfer error in D6

        | 5. SCSIComplete(&stat, &msg, 300 ticks = 5 sec)
        subq.l  #2, %sp
        pea     10(%a3)                 | &stat
        pea     12(%a3)                 | &msg
        move.l  #300, -(%sp)            | timeout ticks
        move.w  #selSCSIComplete, -(%sp)
        .word   _SCSIDispatch
        move.w  (%sp)+, %d0
        bne.s   scsi_done

        | Check transfer result and SCSI status byte (0 = GOOD)
        move.w  %d6, %d0
        bne.s   scsi_done
        tst.w   10(%a3)                 | stat == 0?
        beq.s   scsi_done
        moveq   #ioErr, %d0
        bra.s   scsi_done

scsi_complete_err:
        | Release bus cleanly on CDB failure
        move.w  %d0, %d6
        subq.l  #2, %sp
        pea     10(%a3)
        pea     12(%a3)
        move.l  #60, -(%sp)
        move.w  #selSCSIComplete, -(%sp)
        .word   _SCSIDispatch
        addq.l  #2, %sp
        move.w  %d6, %d0

scsi_done:
        lea     36(%sp), %sp
        movem.l (%sp)+, %d1-%d6/%a0-%a3
        rts

| ============================================================================
| Constant Data (inside resident DRVR block)
| ============================================================================
str_apple_hfs:
        .ascii  "Apple_HFS"
        .byte   0
        .even

| Clean-room 32x32 1-bit hard disk icon (128B icon + 128B mask + location string)
drv_icon_data:
        | 32x32 Icon bitmap (32 longs = 128 bytes): simple clean-room hard drive box
        .long   0x00000000, 0x00000000, 0x00000000, 0x00000000
        .long   0x00000000, 0x00000000, 0x00000000, 0x00000000
        .long   0x00000000, 0x00000000, 0x00000000, 0x00000000
        .long   0x00000000, 0x00000000, 0x00000000, 0x00000000
        .long   0x3FFFFFFC, 0x40000002, 0x80000001, 0x80000001
        .long   0x80000001, 0x80000001, 0x80000001, 0x80000001
        .long   0x87FFFFFF, 0x80000001, 0x8C000001, 0x8C000001
        .long   0x80000001, 0x40000002, 0x3FFFFFFC, 0x00000000
        | 32x32 Mask bitmap (32 longs = 128 bytes)
        .long   0x00000000, 0x00000000, 0x00000000, 0x00000000
        .long   0x00000000, 0x00000000, 0x00000000, 0x00000000
        .long   0x00000000, 0x00000000, 0x00000000, 0x00000000
        .long   0x00000000, 0x00000000, 0x00000000, 0x00000000
        .long   0x3FFFFFFC, 0x7FFFFFFE, 0xFFFFFFFF, 0xFFFFFFFF
        .long   0xFFFFFFFF, 0xFFFFFFFF, 0xFFFFFFFF, 0xFFFFFFFF
        .long   0xFFFFFFFF, 0xFFFFFFFF, 0xFFFFFFFF, 0xFFFFFFFF
        .long   0xFFFFFFFF, 0x7FFFFFFE, 0x3FFFFFFC, 0x00000000
        | Pascal location string for Finder Get Info ("Where:")
        .byte   12
        .ascii  "ResFork SCSI"
        .even

drvr_end:

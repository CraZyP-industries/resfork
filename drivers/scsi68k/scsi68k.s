| ============================================================================
| ResFork Clean-Room 68k & PowerPC (SCSI Manager 4.3) Disk Driver (scsi68k.s)
| License: MIT (see repository LICENSE)
|
| Written from scratch using ONLY public Apple documentation (Inside
| Macintosh: Devices Ch. 1, 3, 4; Files; Memory; Operating System Utilities;
| Apple Tech Note DV12). See CLEAN-ROOM.md for the complete list of references.
|
| Scope:
|   - Dual Start Manager entry points (Inside Macintosh: Devices, Ch. 4):
|       * Offset 0: Classic 68k SCSI Manager (_SCSIDispatch, $A815),
|                   D5.W = SCSI ID (0..6)
|       * Offset 8: SCSI Manager 4.3 (_SCSIAtomic, $A089) for Old World &
|                   New World PowerPC Macs and Quadra AV models,
|                   D5.L = DeviceIdent (diReserved, bus, targetID, LUN)
|   - Apple Partition Map (APM) single Apple_HFS partition discovery
|   - Synchronous block Read / Write via SCSI-2 READ(10) ($28) / WRITE(10) ($2A)
|   - Minimal Device Manager Control & Status support (KillIO, Verify, Format,
|     Eject, DriveIcon, MediaIcon, DriveInfo, DriveStatus)
|   - Position-independent 68000 code (no 68020+ instructions)
| ============================================================================

        .text
        .even

| --- Low-memory globals (Inside Macintosh: OS Utilities & Devices) ----------
        .equ UTableBase,        0x011C  | Ptr to Unit Table (array of DCE handles)
        .equ UnitNtryCnt,       0x01D2  | Word: number of entries in Unit Table
        .equ DrvQHdr,           0x0308  | Drive queue header (qHead at +2 = 0x030A)
        .equ DrvQHead,          0x030A
        .equ jIODone,           0x08FC  | Jump vector to IODone

| --- Toolbox / OS trap words ------------------------------------------------
        .equ _BlockMove,        0xA02E
        .equ _AddDrive,         0xA04E
        .equ _SCSIAtomic,       0xA089  | SCSI Manager 4.3 (D0=selector, A0=pb)
        .equ _DrvrInstallRsrv,  0xA43D
        .equ _NewPtrSysClear,   0xA71E
        .equ _SCSIDispatch,     0xA815

| --- Classic SCSI Manager selectors (Inside Macintosh: Devices, Ch. 3) ------
        .equ selSCSIGet,        1
        .equ selSCSISelect,     2
        .equ selSCSICmd,        3
        .equ selSCSIComplete,   4
        .equ selSCSIRead,       5
        .equ selSCSIWrite,      6

| --- SCSI Manager 4.3 constants (Inside Macintosh: Devices, Ch. 4) ----------
        .equ sm43SelAction,     1       | _SCSIAtomic selector for SCSIAction
        .equ sm43FnExecIO,      0x01    | SCSIExecIO function code
        .equ sm43FnBusInquiry,  0x03    | SCSIBusInquiry function code
        .equ sm43FnCreateXref,  0x85    | SCSICreateRefNumXref function code

        | SCSIPBHdr offsets (36 bytes)
        .equ sm43PBLength,      6       | word
        .equ sm43FuncCode,      8       | byte
        .equ sm43Result,        10      | word
        .equ sm43Device,        12      | long (DeviceIdent)
        .equ sm43Completion,    16      | long
        .equ sm43Flags,         20      | long

        | SCSIExecIOPB offsets (176 bytes minimum)
        .equ sm43DataPtr,       40      | long
        .equ sm43DataLength,    44      | long
        .equ sm43CDBLength,     53      | byte
        .equ sm43SCSIstatus,    60      | byte
        .equ sm43CDB,           68      | 16 bytes
        .equ sm43Timeout,       84      | long
        .equ sm43DataType,      102     | byte (0 = scsiDataBuffer)
        .equ sm43TransferType,  103     | byte (0 = scsiTransferBlind)
        .equ sm43MinIOPBSize,   176

        | SCSIBusInquiryPB offsets (172 bytes)
        .equ sm43BusInqSize,    172
        .equ sm43BusIOpbSize,   44      | word
        .equ sm43BusSlotNum,    165     | byte (scsiHBAslotNumber)
        .equ sm43BusSRsrcID,    166     | word (scsiSIMsRsrcID)

        | SCSIDriverPB offsets (44 bytes)
        .equ sm43DrvPBSize,     44
        .equ sm43DrvRefNum,     36      | word (scsiDriver)
        .equ sm43DrvFlags,      38      | word (scsiDriverFlags)

        | scsiFlags values
        .equ sm43FlagsRead,     0x60000000 | scsiDirectionIn | scsiDisableAutosense
        .equ sm43FlagsWrite,    0xA0000000 | scsiDirectionOut | scsiDisableAutosense

| --- SCSI TIB opcodes -------------------------------------------------------
        .equ tibScInc,          1
        .equ tibScStop,         7

| --- Device Manager / AuxDCE offsets (Inside Macintosh: Devices, Ch. 1) -----
        .equ dCtlDriver,        0
        .equ dCtlFlags,         4
        .equ dCtlStorage,       20
        .equ dCtlRefNum,        24
        .equ dCtlSlot,          40      | byte
        .equ dCtlSlotId,        41      | byte
        .equ dCtlExtDev,        50      | byte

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
        .equ privSCSIID,        0       | word: SCSI target ID (0..6 classic, or targetID)
        .equ privDriveNum,      2       | word: Mac drive number (>= 8)
        .equ privPartStart,     4       | long: physical start LBA of Apple_HFS
        .equ privPartCount,     8       | long: block count of Apple_HFS
        .equ privQFlags,        12      | long: DrvQEl 4-byte flags prefix
        .equ privDrvQEl,        16      | 16 bytes: DrvQEl
        .equ privUseSM43,       32      | word: 0 = classic _SCSIDispatch, 1 = SM4.3 _SCSIAtomic
        .equ privIOPBSize,      34      | word: allocated SCSIExecIOPB size (>= 176)
        .equ privDevIdent,      36      | long: SM4.3 DeviceIdent (0, bus, targetID, LUN)
        .equ privIOPBPtr,       40      | long: pre-allocated SCSIExecIOPB pointer
        .equ privSize,          44      | total bytes

| --- Apple Partition Map offsets --------------------------------------------
        .equ pmSigVal,          0x504D  | "PM"
        .equ pmMapBlkCnt,       4
        .equ pmPyPartStart,     8
        .equ pmPartBlkCnt,      12
        .equ pmParType,         48

| ============================================================================
| Start Manager Entry Points (Inside Macintosh: Devices, Ch. 4)
|   Offset 0: Classic 68k Start Manager, D5.W = SCSI ID (0..6)
|   Offset 8: SCSI Manager 4.3 Start Manager, D5.L = DeviceIdent
| ============================================================================
_start:
        bra.w   boot_install_classic    | offset 0..3 (4 bytes)
        nop                             | offset 4..5 (2 bytes)
        nop                             | offset 6..7 (2 bytes)
_start_sm43:
        bra.w   boot_install_sm43       | offset 8..11 (4 bytes)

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
        .ascii  ".ResForkSCSI0"         | +19..31: patched with '0'..'7'
        .even

| ============================================================================
| boot_install_classic (Offset 0):
|   Classic 68k Macintosh Start Manager entry point.
|   Input: D5.W = SCSI ID (0..6).
| ============================================================================
boot_install_classic:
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

        | Allocate private storage BEFORE dereferencing the unlocked DCE handle
        moveq   #privSize, %d0
        .word   _NewPtrSysClear
        tst.l   %d0
        bne.w   boot_fail
        movea.l %a0, %a4                | A4 = drvPriv pointer
        move.w  %d5, privSCSIID(%a4)
        clr.w   privUseSM43(%a4)

        | Install DCE into Unit Table via _DrvrInstallRsrvMem
        move.w  %d7, %d0                | D0.W = refNum
        .word   _DrvrInstallRsrv
        tst.w   %d0
        bne.w   boot_fail

        | Fetch DCE pointer from UTableBase[unitNum]
        movea.l UTableBase, %a0
        move.w  %d6, %d0
        lsl.w   #2, %d0                 | unitNum * 4
        movea.l 0(%a0, %d0.w), %a0      | A0 = DCE handle
        move.l  %a0, %d0
        beq.w   boot_fail
        movea.l (%a0), %a2              | A2 = DCE pointer

        | Populate DCE fields
        move.l  %a3, dCtlDriver(%a2)    | direct Ptr (dRAMBased = 0)
        move.w  #(drvrFlagsVal + dOpenedMask), dCtlFlags(%a2)
        move.w  %d7, dCtlRefNum(%a2)
        move.l  %a4, dCtlStorage(%a2)

        bra.w   boot_scan_apm

| ============================================================================
| boot_install_sm43 (Offset 8):
|   SCSI Manager 4.3 Start Manager entry point (PowerPC Macs & Quadra AV).
|   Input: D5.L = DeviceIdent (byte 0: reserved, 1: bus, 2: targetID, 3: LUN).
| ============================================================================
boot_install_sm43:
        movem.l %d1-%d7/%a0-%a6, -(%sp)

        | Extract targetID -> D2.W, LUN -> D3.W, bus -> D4.W
        move.l  %d5, %d0
        moveq   #0, %d3
        move.b  %d0, %d3                | D3.W = LUN
        lsr.l   #8, %d0
        moveq   #0, %d2
        move.b  %d0, %d2                | D2.W = targetID
        lsr.l   #8, %d0
        moveq   #0, %d4
        move.b  %d0, %d4                | D4.W = bus

        | Choose Unit Table slot (D6.W = unitNum):
        | If bus == 0 && targetID <= 6 && LUN == 0, use reserved slot 32 + targetID.
        tst.w   %d4
        bne.s   sm43_alloc_unit
        tst.w   %d3
        bne.s   sm43_alloc_unit
        cmpi.w  #6, %d2
        bhi.s   sm43_alloc_unit

        move.w  %d2, %d6
        addi.w  #32, %d6                | virtual bus unit 32..38
        bra.s   sm43_unit_ready

sm43_alloc_unit:
        | Scan UTableBase starting at unit 39 up to UnitNtryCnt for a free slot
        movea.l UTableBase, %a0
        move.w  UnitNtryCnt, %d1
        moveq   #39, %d6
sm43_scan_ut:
        cmp.w   %d1, %d6
        bge.w   boot_fail
        move.w  %d6, %d0
        lsl.w   #2, %d0
        tst.l   0(%a0, %d0.w)
        beq.s   sm43_unit_ready
        addq.w  #1, %d6
        bra.s   sm43_scan_ut

sm43_unit_ready:
        move.w  %d6, %d7
        not.w   %d7                     | D7.W = refNum = -(unitNum + 1)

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

        | Patch last char of driver name with '0' + (targetID & 7)
        move.b  %d2, %d0
        andi.b  #7, %d0
        addi.b  #'0', %d0
        move.b  %d0, (drvr_name - drvr_header + 13)(%a3)

        | Allocate private storage
        moveq   #privSize, %d0
        .word   _NewPtrSysClear
        tst.l   %d0
        bne.w   boot_fail
        movea.l %a0, %a4                | A4 = drvPriv pointer
        move.w  %d2, privSCSIID(%a4)
        move.w  #1, privUseSM43(%a4)
        move.l  %d5, privDevIdent(%a4)

        | Query SIM via SCSIBusInquiry (172 bytes on stack) to get scsiIOpbSize,
        | scsiHBAslotNumber, and scsiSIMsRsrcID
        lea     -sm43BusInqSize(%sp), %sp
        movea.l %sp, %a0
        move.w  #(sm43BusInqSize/2 - 1), %d0
sm43_clr_bi:
        clr.w   (%a0)+
        dbf     %d0, sm43_clr_bi

        movea.l %sp, %a0
        move.w  #sm43BusInqSize, sm43PBLength(%a0)
        move.b  #sm43FnBusInquiry, sm43FuncCode(%a0)
        move.l  %d5, sm43Device(%a0)
        moveq   #sm43SelAction, %d0
        .word   _SCSIAtomic

        | Extract scsiIOpbSize (min 176, rounded up to even), slotNum, sRsrcID
        move.w  #sm43MinIOPBSize, %d1
        moveq   #0, %d4                 | high byte = slotNum, low byte = sRsrcID
        tst.w   %d0
        bne.s   sm43_bi_done
        move.w  sm43BusIOpbSize(%sp), %d0
        cmp.w   %d1, %d0
        bls.s   sm43_bi_slot
        move.w  %d0, %d1
        addq.w  #1, %d1
        andi.w  #0xFFFE, %d1            | ensure even size
sm43_bi_slot:
        move.b  sm43BusSlotNum(%sp), %d4
        lsl.w   #8, %d4
        move.b  (sm43BusSRsrcID+1)(%sp), %d4
sm43_bi_done:
        lea     sm43BusInqSize(%sp), %sp
        move.w  %d1, privIOPBSize(%a4)

        | Pre-allocate reusable SCSIExecIOPB in System Heap
        moveq   #0, %d0
        move.w  %d1, %d0
        .word   _NewPtrSysClear
        tst.l   %d0
        bne.w   boot_fail
        move.l  %a0, privIOPBPtr(%a4)

        | Install DCE into Unit Table via _DrvrInstallRsrvMem
        move.w  %d7, %d0
        .word   _DrvrInstallRsrv
        tst.w   %d0
        bne.w   boot_fail

        | Fetch DCE pointer from UTableBase[unitNum] (no heap calls while A2 live)
        movea.l UTableBase, %a0
        move.w  %d6, %d0
        lsl.w   #2, %d0
        movea.l 0(%a0, %d0.w), %a0      | A0 = DCE handle
        move.l  %a0, %d0
        beq.w   boot_fail
        movea.l (%a0), %a2              | A2 = DCE pointer

        | Populate AuxDCE fields (including PRAM startup fields per IM: Devices Ch. 4)
        move.l  %a3, dCtlDriver(%a2)
        move.w  #(drvrFlagsVal + dOpenedMask), dCtlFlags(%a2)
        move.w  %d7, dCtlRefNum(%a2)
        move.l  %a4, dCtlStorage(%a2)
        move.b  %d4, dCtlSlotId(%a2)
        lsr.w   #8, %d4
        move.b  %d4, dCtlSlot(%a2)
        | dCtlExtDev = (targetID << 3) | (LUN & 7)
        move.w  %d2, %d0
        andi.w  #0x1F, %d0
        lsl.w   #3, %d0
        andi.w  #7, %d3
        or.w    %d3, %d0
        move.b  %d0, dCtlExtDev(%a2)

        | Register (DeviceIdent -> refNum) with XPT via SCSICreateRefNumXref (0x85)
        lea     -sm43DrvPBSize(%sp), %sp
        movea.l %sp, %a0
        moveq   #(sm43DrvPBSize/2 - 1), %d0
sm43_clr_xr:
        clr.w   (%a0)+
        dbf     %d0, sm43_clr_xr

        movea.l %sp, %a0
        move.w  #sm43DrvPBSize, sm43PBLength(%a0)
        move.b  #sm43FnCreateXref, sm43FuncCode(%a0)
        move.l  %d5, sm43Device(%a0)
        move.w  %d7, sm43DrvRefNum(%a0)
        moveq   #sm43SelAction, %d0
        .word   _SCSIAtomic
        lea     sm43DrvPBSize(%sp), %sp

| ============================================================================
| boot_scan_apm:
|   Shared APM partition scan and Drive Queue registration.
|   Expects: A4 = drvPriv*, D7.W = refNum.
| ============================================================================
boot_scan_apm:
        | Allocate 512-byte sector buffer on stack to scan Apple Partition Map
        lea     -512(%sp), %sp
        movea.l %sp, %a5                | A5 = 512-byte APM buffer

        | Read block 1 (first APM entry) to get pmMapBlkCnt
        move.w  privSCSIID(%a4), %d0    | scsiID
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

        move.w  privSCSIID(%a4), %d0    | scsiID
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
        | Compare pmParType(A5) with "Apple_HFS\0" (10 bytes)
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
|   Dispatches synchronous SCSI-2 READ(10) / WRITE(10) to either:
|     - SCSI Manager 4.3 (_SCSIAtomic, $A089) when privUseSM43(A4) != 0
|     - Classic SCSI Manager (_SCSIDispatch, $A815) when privUseSM43(A4) == 0
|   Inputs:
|     A4   = drvPriv*
|     D0.W = SCSI target ID (0..6, used by classic path)
|     D1.L = starting 512-byte physical LBA
|     D2.L = number of 512-byte blocks (1..128)
|     D3.W = 0 for Read, non-zero for Write
|     A0   = data buffer pointer
|   Output:
|     D0.W = 0 (noErr) or non-zero error
|   Preserves: D1-D7, A0-A6
| ============================================================================
scsi_rw_blocks:
        tst.w   privUseSM43(%a4)
        bne.w   scsi_rw_sm43

        | --- Classic 68k SCSI Manager ($A815) path ---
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
| scsi_rw_sm43:
|   Synchronous SCSI-2 READ(10) / WRITE(10) via SCSI Manager 4.3 (_SCSIAtomic).
|   Inputs: A4 = drvPriv*, D1.L = LBA, D2.L = blocks, D3.W = isWrite, A0 = buf.
| ============================================================================
scsi_rw_sm43:
        movem.l %d1-%d4/%a0-%a2, -(%sp)
        movea.l %a0, %a2                | A2 = caller buffer pointer
        movea.l privIOPBPtr(%a4), %a1   | A1 = pre-allocated SCSIExecIOPB*

        | Zero the entire SCSIExecIOPB (privIOPBSize bytes, always even)
        movea.l %a1, %a0
        move.w  privIOPBSize(%a4), %d0
        lsr.w   #1, %d0
        subq.w  #1, %d0
sm43_clr_io:
        clr.w   (%a0)+
        dbf     %d0, sm43_clr_io

        | Populate SCSIPBHdr
        move.w  privIOPBSize(%a4), sm43PBLength(%a1)
        move.b  #sm43FnExecIO, sm43FuncCode(%a1)
        move.l  privDevIdent(%a4), sm43Device(%a1)
        | sm43Completion = 0 (synchronous)

        | Direction flags + CDB opcode
        tst.w   %d3
        bne.s   sm43_is_write
        move.l  #sm43FlagsRead, sm43Flags(%a1)
        move.b  #0x28, sm43CDB+0(%a1)   | READ(10)
        bra.s   sm43_cdb_fill
sm43_is_write:
        move.l  #sm43FlagsWrite, sm43Flags(%a1)
        move.b  #0x2A, sm43CDB+0(%a1)   | WRITE(10)

sm43_cdb_fill:
        move.l  %d1, sm43CDB+2(%a1)     | 32-bit big-endian LBA (offset 70, even)
        move.w  %d2, %d0
        move.b  %d0, sm43CDB+8(%a1)     | count low byte
        lsr.w   #8, %d0
        move.b  %d0, sm43CDB+7(%a1)     | count high byte
        move.b  #10, sm43CDBLength(%a1)

        | Data buffer & byte length
        move.l  %a2, sm43DataPtr(%a1)
        move.l  %d2, %d0
        moveq   #9, %d4
        lsl.l   %d4, %d0                | blocks * 512
        move.l  %d0, sm43DataLength(%a1)

        | Timeout = 5000 ms, scsiDataType = 0 (buffer), scsiTransferType = 0 (blind/DMA)
        move.l  #5000, sm43Timeout(%a1)

        | Call SCSIAction(A0 = pb) via _SCSIAtomic ($A089, D0 = 1)
        movea.l %a1, %a0
        moveq   #sm43SelAction, %d0
        .word   _SCSIAtomic
        tst.w   %d0
        bne.s   sm43_io_fail
        move.w  sm43Result(%a1), %d0
        bne.s   sm43_io_fail
        tst.b   sm43SCSIstatus(%a1)
        bne.s   sm43_io_fail

        moveq   #noErr, %d0
        bra.s   sm43_io_done

sm43_io_fail:
        moveq   #ioErr, %d0

sm43_io_done:
        movem.l (%sp)+, %d1-%d4/%a0-%a2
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

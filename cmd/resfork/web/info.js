// Descriptions and the reusable info button for the ResFork web UI.
const INFO = {
  tabDashboard: {"name":"Dashboard","text":"Shows server settings, recent activity, and a quick check of the share root for metadata problems.","at":[{"sel":"h2","text":["Activity and server status"]}]},
  tabBrowse: {"name":"Share Browser","text":"Browse folders on the share, add files, and select a file to view or change its Mac metadata.","at":["#filesTitle"]},
  tabAudit: {"name":"Audit","text":"Checks the share for missing Type/Creator codes and damaged, duplicate, or orphaned metadata without changing files.","at":["#fixTitle",{"sel":"h2","text":["Audit share"]}]},
  tabMigrate: {"name":"Migrate","text":"Copies resource forks and Finder info from sidecar files into the server's configured storage backend.","at":[{"sel":"#tab-migrate .page-head h2","text":["Move old metadata files"]},{"sel":"h2","text":["Migrate sidecars"]}]},
  tabLookup: {"name":"Lookup","text":"Searches the built-in offline catalog of Classic Mac Type and Creator codes.","at":[{"sel":"#tab-lookup .page-head h2","text":["Look up Type/Creator codes"]}]},
  tabHFS: {"name":"HFS Images","text":"Browse and extract Mac disk images, or create images for floppies, BlueSCSI, and ZuluSCSI.","at":[{"sel":"#tab-hfs .page-head h2","text":["Disk images"]}]},
  tabRules: {"name":"Rules","text":"Manage your own rules for recognizing files and assigning Type and Creator codes.","at":[{"sel":"#tab-rules .page-head h2","text":["File recognition rules"]}]},
  readOnly: {"name":"Read-only mode","text":"This server lets you browse and preview files, but it blocks changes to the share.","at":["#roBadge"]},
  auth: {"name":"Authentication token","text":"Enter the token configured on this ResFork server, which the page keeps for this browser tab until you sign out or close the tab.","at":["#authInput"]},
  backend: {"name":"Backend","text":"This is where Mac resource forks and Finder info are stored: xattr keeps them as file attributes, while appledouble and dotunderscore use separate sidecar files.","at":[{"sel":"#status .k","text":["Backend"]},{"sel":"#files th","text":["Backend"]},{"sel":"#inspector tbody th","text":["Backend"]}]},
  watch: {"name":"Watched folder","text":"ResFork watches this folder and automatically unpacks incoming archives and Mac transfer files once they stop changing.","at":[{"sel":"#status .k","text":["Watched dir"]}]},
  root: {"name":"Share root","text":"This is the top folder on the server that the web UI can browse and work in.","at":[{"sel":"#status .k","text":["Share root"]}]},
  autoFixStatus: {"name":"Auto fix-tc","text":"When on, the watcher writes missing Type and Creator codes to new or changed files in the watched folder.","at":[{"sel":"#status .k","text":["Auto fix-tc"]}]},
  poll: {"name":"Poll interval","text":"How often ResFork checks the watched folder for new or changed files.","at":[{"sel":"#status .k","text":["Poll interval"]}]},
  listen: {"name":"Listen","text":"The address and port where this server accepts connections.","at":[{"sel":"#status .k","text":["Listen"]}]},
  mode: {"name":"Mode","text":"Read/Write lets you change files on the share, while Read-Only only allows browsing and previews.","at":[{"sel":"#status .k","text":["Mode"]}]},
  authStatus: {"name":"Authentication","text":"When enabled, requests to manage or read the share need the server's access token.","at":[{"sel":"#status .k","text":["Auth"]}]},
  activity: {"name":"Recent activity","text":"Shows up to 50 recent events held in memory since the server started.","at":[{"sel":"h2","text":["Recent activity"]}]},
  quickAudit: {"name":"Quick audit summary","text":"Shows metadata problems across the whole share, checked when this page loaded. Use the Audit tab to run a fresh scan.","at":[{"sel":"h2","text":["Quick audit summary"]}]},
  crumbs: {"name":"Current folder","text":"Open a folder by selecting it, or select a file to inspect it. Uploaded and fetched files are saved in the folder shown here.","at":["#crumbs"]},
  uploadUnpack: {"name":"Auto-unpack for uploads","text":"After uploading, write unpacked files with their resource forks and Finder info, keeping the uploaded file. Turn this off for plain files that aren't archives or Mac transfer files.","at":["#uploadUnpack"]},
  upload: {"name":"Upload File","text":"Choose a file to upload to the current folder; the upload starts as soon as you choose it. If a file with the same name already exists, the upload is refused and the existing file is kept.","at":["#btnUpload"]},
  fetchUrl: {"name":"Archive URL","text":"Enter a direct HTTP or HTTPS link to a file. Private and local network addresses are blocked unless the server allows them.","at":["#fetchUrl"]},
  fetchUnpack: {"name":"Auto-unpack for URL downloads","text":"After downloading, write unpacked files with their resource forks and Finder info, keeping the downloaded file. Uncheck this if the link is to a plain file.","at":["#fetchUnpack"]},
  fetchFix: {"name":"Auto-fix","text":"After downloading, this changes Finder metadata to fill in missing Type and Creator codes and repair icon flags. Existing Type and Creator codes are kept.","at":["#fetchFix"]},
  fetch: {"name":"Fetch URL","text":"Downloads the file from the URL into the current folder on the server. It stops without overwriting if a file with the same name already exists.","at":["#btnFetch"]},
  dataFork: {"name":"Data fork","text":"The main contents of a file, such as text, an image, or audio.","at":[{"sel":"#files th","text":["Data"]},{"sel":"#inspector tbody th","text":["Data fork"]},{"sel":"#hfsTable th","text":["Data Fork"]}]},
  resourceFork: {"name":"Resource fork","text":"The second part of a Classic Mac file, which can hold icons, sounds, menus, and other resources.","at":[{"sel":"#files th","text":["Resource"]},{"sel":"#inspector tbody th","text":["Resource fork"]},{"sel":"#hfsTable th","text":["Resource Fork"]}]},
  type: {"name":"Type","text":"A four-character code that tells Classic Mac OS what kind of file this is, such as TEXT.","at":[{"sel":"#files th","text":["Type"]},{"sel":"#inspector tbody th","text":["Type"]},"#tcType","#rlType",{"sel":"#hfsTable th","text":["Type"]},{"sel":"#lkTable th","text":["Type"]}]},
  creator: {"name":"Creator","text":"A four-character code that tells Classic Mac OS which application made or should open the file, such as ttxt for SimpleText.","at":[{"sel":"#files th","text":["Creator"]},{"sel":"#inspector tbody th","text":["Creator"]},"#tcCreator","#rlCreator",{"sel":"#hfsTable th","text":["Creator"]},{"sel":"#lkTable th","text":["Creator"]}]},
  inspector: {"name":"File Inspector","text":"Shows the selected file's forks and Finder metadata, and lets you change, unpack, or pack it.","at":["#inspector > h2:first-child", "#inspector .detail-head h2"]},
  finderFlags: {"name":"Finder flags","text":"Settings such as labels, visibility, and icon behavior, shown as a hexadecimal number.","at":[{"sel":"#inspector tbody th","text":["Finder flags"]},{"sel":"#hfsTable th","text":["Flags"]}]},
  sidecar: {"name":"Sidecar","text":"The separate file that stores this item's resource fork and Finder metadata.","at":[{"sel":"#inspector tbody th","text":["Sidecar"]}]},
  resources: {"name":"Resources and icons","text":"Shows the contents of this file's resource fork, including icons, versions, sounds, and text. Viewing these doesn't change the file.","at":[{"sel":"#rsrcBox h2","text":["Resources & Icons"]}]},
  flagsValue: {"name":"Flags","text":"The complete Finder flags value in hexadecimal (such as 0x2000) or decimal. Saving it replaces all existing Finder flags.","at":["#tcFlags"]},
  setTC: {"name":"Set Type/Creator","text":"Writes these codes and flags to the file, overwriting its current Finder metadata but leaving the file contents unchanged.","at":["#btnSet"]},
  fixPrev: {"name":"Preview fix-tc","text":"Shows which Type and Creator codes ResFork would detect and write, without changing the file.","at":["#btnFixPrev"]},
  fix: {"name":"Apply fix-tc","text":"Writes the detected Type and Creator to the file's Finder metadata. By default it only fills in missing codes.","at":["#btnFix"]},
  force: {"name":"Force","text":"When checked, fix-tc can overwrite existing Type and Creator codes with the ones it detects.","at":["#fixForce"]},
  label: {"name":"Finder label","text":"Choose the color label shown in the Classic Mac Finder; nothing changes until you press Save Flags.","at":["#flgLabel"]},
  bundle: {"name":"HasBundle","text":"Tells the Finder that this file contains a bundle describing its icons and file types.","at":["#flgBundle"]},
  custom: {"name":"HasCustomIcon","text":"Tells the Finder to show the custom icon stored with this file.","at":["#flgCustom"]},
  invisible: {"name":"Invisible","text":"Hides the file from normal Finder windows.","at":["#flgInvis"]},
  stationery: {"name":"Stationery","text":"Marks the document as a template that opens as a new untitled copy.","at":["#flgStat"]},
  inited: {"name":"Inited","text":"Marks the file as already processed by the Finder; clearing it makes the Finder look at the file again.","at":["#flgInit"]},
  saveFlags: {"name":"Save Flags","text":"Changes the file's Finder metadata to use the label and flags selected here.","at":["#btnSaveFlags"]},
  iconsPrev: {"name":"Fix Icons (Dry Run)","text":"Shows the icon and bundle flag changes ResFork would make, and any desktop files it would delete, without changing anything.","at":["#btnFixIconsPrev"]},
  iconsApply: {"name":"Fix Icons (Apply)","text":"Changes this file's Finder flags to match the icons and bundles in its resource fork. If strip Desktop DB is checked, it also deletes this file when it is named Desktop DB or Desktop DF.","at":["#btnFixIcons"]},
  stripDB: {"name":"Strip Desktop DB","text":"Makes Fix Icons delete the selected file if it is Desktop DB or Desktop DF, the databases the Finder uses to store icon information.","at":["#fixIconsStripDB"]},
  unpackPrev: {"name":"Preview unpack","text":"Shows where the unpacked contents would be written, without writing any files.","at":["#btnUnpackPrev"]},
  unpack: {"name":"Unpack","text":"Writes the unpacked contents next to this file and keeps the original. It stops if the output files already exist.","at":["#btnUnpack"]},
  download: {"name":"Download MacBinary .bin","text":"Downloads a single MacBinary file containing both forks and the Finder info to your device. No file is created on the share.","at":["#btnDownload"]},
  pack: {"name":"Pack .bin next to file","text":"Creates a MacBinary file containing both forks and Finder info next to the original. It stops if that packed file already exists.","at":["#btnPack"]},
  btnHFS: {"name":"Inspect HFS Image","text":"Opens this file in the HFS Images tab to list its contents, without changing it.","at":["#btnHFS"]},
  auditPath: {"name":"Audit path","text":"The folder to scan, relative to the share root. Leave it empty to scan from the root.","at":["#auditPath"]},
  recursive: {"name":"Recursive","text":"When checked, include all subfolders; when unchecked, process only the chosen folder.","at":["#auditRec","#migRec"]},
  auditRun: {"name":"Run audit","text":"Scans for missing Type/Creator codes, damaged or duplicate metadata, and orphaned sidecar files. This only reports problems and doesn't repair files.","at":["#auditRun"]},
  migPath: {"name":"Migration path","text":"The folder containing sidecar files, relative to the share root. Leave it empty to use the whole share.","at":["#migPath"]},
  migClean: {"name":"Remove sidecars after migration","text":"Deletes each original sidecar file after it is migrated successfully. Leave this unchecked to keep the original sidecar files.","at":["#migClean"]},
  migPrev: {"name":"Preview migration","text":"Lists the sidecar files that would be migrated, without writing or deleting anything.","at":["#migPreview"]},
  migApply: {"name":"Apply migration","text":"Writes the sidecar metadata into the server's configured backend, which can overwrite metadata already stored there.","at":["#migApply"]},
  lookupSec: {"name":"Type/Creator Lookup","text":"Look up codes in the offline catalog; searching doesn't change files or detection rules. Every filter you fill in must match.","at":[{"sel":"h2","text":["Type/Creator Lookup"]}]},
  lkQ: {"name":"Search","text":"Find text anywhere in the codes, application, publisher, description, or extensions, ignoring capitalization.","at":["#lkQ"]},
  lkType: {"name":"Type filter","text":"Find an exact Type code, including any spaces, such as PDF followed by a space. Capitalization matters unless you ignore case.","at":["#lkType"]},
  lkCreator: {"name":"Creator filter","text":"Find an exact Creator code, including any spaces. Capitalization matters unless you ignore case.","at":["#lkCreator"]},
  lkExt: {"name":"Extension filter","text":"Find files with this extension, with or without the leading dot.","at":["#lkExt"]},
  lkGroup: {"name":"Group","text":"Limit results to a category of files or applications.","at":["#lkGroup"]},
  lkIC: {"name":"Ignore case","text":"Treat uppercase and lowercase letters as the same when matching the Type and Creator filters.","at":["#lkIC"]},
  lkLimit: {"name":"Limit","text":"The maximum number of matching catalog entries to display.","at":["#lkLimit"]},
  lkActions: {"name":"Lookup actions","text":"Use in Inspector fills in the selected file's Type and Creator fields without saving, or copies the codes if no file is selected. Copy puts the codes on your clipboard.","at":[{"sel":"#lkTable th","text":["Actions"]}]},
  hfsSec: {"name":"HFS Disk Images","text":"Read Classic HFS, HFS+, and HFSX disk images stored on the share, including Disk Copy, DMG, and Toast images.","at":[{"sel":"h2","text":["HFS Disk Images"]}]},
  hfsPath: {"name":"Image path","text":"Enter the disk image path relative to the share root, such as images/disk.dsk.","at":["#hfsPath"]},
  hfsInspect: {"name":"Inspect","text":"Lists the disk image's volume details and contents without changing the image.","at":["#hfsInspect"]},
  hfsFind: {"name":"Find images in share","text":"Searches non-hidden folders for .dsk, .img, .dc42, .toast, and .hfs files, stopping after 500 folders or 200 images. You can still type the path of another image, such as a .dmg file.","at":["#hfsFind"]},
  hfsFilesystem: {"name":"Filesystem","text":"The disk format inside the image: Classic HFS or Mac OS Extended (HFS+ or HFSX).","at":[{"sel":"#hfsVol .k","text":["Filesystem"]}]},
  hfsContainer: {"name":"Container","text":"The outer format that holds the disk image, such as a raw image, Disk Copy, or a partitioned disk.","at":[{"sel":"#hfsVol .k","text":["Container"]}]},
  hfsBlock: {"name":"Block size","text":"The size of one storage unit on this volume; each file uses one or more whole blocks.","at":[{"sel":"#hfsVol .k","text":["Block size"]}]},
  hfsExtractSec: {"name":"Extract image","text":"Copies the inspected image's files and folders onto the share, keeping both forks and Finder info.","at":[{"sel":"h2","text":["Extract image"]}]},
  hfsOut: {"name":"Extraction output folder","text":"Choose a subfolder of the share root, or leave this empty to use a folder named after the image with -extracted added. Changing it requires a new preview.","at":["#hfsOut"]},
  hfsBackend: {"name":"Extraction backend","text":"Choose how to store extracted resource forks and Finder info: xattr as file attributes, appledouble in .AppleDouble folders, or dotunderscore as ._ files.","at":["#hfsBackend"]},
  hfsPreview: {"name":"Preview Extract","text":"Shows what extracting would write and enables Extract Image, without changing any files.","at":["#hfsPreview"]},
  hfsExtract: {"name":"Extract Image","text":"Writes the image's contents to the output folder. If a file with the same name already exists, nothing is written. The original image stays unchanged.","at":["#hfsExtract"]},
  hfsFixIcons: {"name":"Fix Icons in Image","text":"Creates a Classic HFS copy named after the image with -fixed added, repairing icon flags and leaving out Desktop DB and Desktop DF files. If a file with that output name already exists, it is kept and nothing is written. The original image stays unchanged.","at":["#hfsFixIconsBtn"]},
  createSec: {"name":"Pack Folder to HFS Image","text":"Builds a Classic HFS disk image from a folder, including resource forks and Finder info.","at":[{"sel":"h2","text":["Pack Folder to HFS Image"]}]},
  createSrc: {"name":"Source folder","text":"The folder on the share whose contents go into the image.","at":["#hfsCreateSrc"]},
  createOut: {"name":"Output image","text":"The path for the new image, which must be outside the source folder. Leave it empty to save the image beside the source folder.","at":["#hfsCreateOut"]},
  createName: {"name":"Volume name","text":"The disk name the Mac displays, up to 27 characters. Leave it empty to use the folder name.","at":["#hfsCreateName"]},
  createSize: {"name":"Image size","text":"Auto chooses a size that fits the contents, or you can choose a fixed floppy or hard disk size. Packing fails if the contents don't fit.","at":["#hfsCreateSize"]},
  createFS: {"name":"Filesystem","text":"Choose Classic HFS (Mac OS Standard, System 6 to OS 9) or HFS+ (Mac OS Extended, Mac OS 8.1 and later).","at":["#hfsCreateFS"]},
  createFormat: {"name":"Image format","text":"Raw creates a plain .dsk or .img file, Disk Copy 4.2 wraps the disk with a header for older Mac utilities, and Apple Partition Map creates a partitioned .hda image for BlueSCSI or emulators.","at":["#hfsCreateFmt"]},
  createBootable: {"name":"Bootable","text":"Writes an Apple Partition Map with a clean-room 68k/PowerPC SCSI Manager 4.3 disk driver (Apple_Driver43, unless you upload your own), Classic HFS boot blocks, and New World Open Firmware tbxi blessing.","at":["#hfsCreateBootable"]},
  createBless: {"name":"Bless folder","text":"Folder to bless as the System Folder. Leave empty (auto) to bless a top-level System Folder containing System, enter none to disable, or enter a relative folder path.","at":["#hfsCreateBless"]},
  createDriver: {"name":"Driver binary","text":"Optional custom 68k or PowerPC SCSI driver binary to embed in the driver partition instead of the built-in clean-room driver.","at":["#hfsCreateDriver"]},
  createMeta: {"name":"Source metadata","text":"Choose where to read resource forks and Finder info: auto checks attributes first, then sidecar files. Plain ignores that metadata and packs only the main file contents.","at":["#hfsCreateBackend"]},
  createBtn: {"name":"Pack Folder to HFS Image","text":"Writes a disk image from the source folder. If a file already exists at the output path, it is kept and nothing is written. The source folder stays unchanged.","at":["#hfsCreateBtn"]},
  bsSec: {"name":"BlueSCSI / ZuluSCSI Image Prep","text":"Makes a named image file for a BlueSCSI or ZuluSCSI SD card. Copy the resulting file to the card yourself.","at":[{"sel":"h2","text":["BlueSCSI / ZuluSCSI Image Prep"]}]},
  bsSrc: {"name":"BlueSCSI source","text":"Enter a folder or an existing disk image to turn into a hard disk image. CD-ROM mode requires an existing disc image.","at":["#bsSrc"]},
  bsOut: {"name":"BlueSCSI output folder","text":"Where to save the prepared image; the folder is created if it doesn't exist. Leave it empty to use the folder containing the source.","at":["#bsOutDir"]},
  bsLabel: {"name":"BlueSCSI label","text":"A name of up to 32 characters used in the output filename; it also names the volume when you pack a folder. Other characters become underscores.","at":["#bsLabel"]},
  bsKind: {"name":"Device kind","text":"Create a Classic HFS hard disk (.hda) or a CD-ROM (.iso) image.","at":["#bsKind"]},
  bsID: {"name":"SCSI ID","text":"The device number from 0 to 6 that BlueSCSI or ZuluSCSI will use. Give each device a different ID; the Mac itself usually uses 7.","at":["#bsID"]},
  bsSize: {"name":"Hard disk size","text":"Choose the size of the hard disk image, or use auto to fit the contents.","at":["#bsSize"]},
  bsStrip: {"name":"Strip Desktop DB/DF","text":"Leaves Desktop, Desktop DB, and Desktop DF files at the top of the source out of the new hard disk image, so the Finder rebuilds them.","at":["#bsStripDesktop"]},
  bsPreview: {"name":"Output filename preview","text":"Shows the filename that BlueSCSI and ZuluSCSI will read to identify the device type, SCSI ID, and sector size.","at":["#bsPreview"]},
  bsBtn: {"name":"Prepare BlueSCSI Image","text":"Writes the prepared image to the output folder. If a file with the same name already exists, it is kept and nothing is written. It doesn't write to an SD card.","at":["#bsBtn"]},
  rulesSec: {"name":"Custom Type/Creator Rules","text":"Your rules help ResFork assign Type and Creator codes. All rules that match file contents are checked before any rules that match file extensions.","at":[{"sel":"h2","text":["Custom Type/Creator Rules"]}]},
  ruleActions: {"name":"Rule actions","text":"Edit loads a rule into the form below, and Delete removes it from this list. Neither change is written to disk until you press Save Rules.","at":[{"sel":"#rulesTableWrap th","text":["Actions"]}]},
  rulesSave: {"name":"Save Rules","text":"Overwrites the custom rules file with this list and applies the rules immediately. It doesn't change existing files until another action repairs them.","at":["#rulesSave"]},
  rulesReload: {"name":"Reload rules","text":"Discards unsaved rule changes and loads the custom rules file again.","at":["#rulesReload"]},
  ruleForm: {"name":"Custom rule form","text":"Create or edit a rule using at least one extension or a pattern of file contents.","at":["#ruleFormTitle"]},
  rlName: {"name":"Rule name","text":"An optional name that identifies this rule in lists and results.","at":["#rlName"]},
  rlExt: {"name":"Extensions","text":"Enter one or more file extensions separated by commas, such as .foo, .bar. If the rule also has a content pattern, only that pattern is used.","at":["#rlExt"]},
  rlMagic: {"name":"Magic (ASCII)","text":"Enter readable characters that identify the file's contents, such as SIT!.","at":["#rlMagic"]},
  rlHex: {"name":"Magic Hex","text":"Enter identifying bytes as hexadecimal, such as 53 49 54 21. This takes priority if you also enter ASCII magic.","at":["#rlHex"]},
  rlOffset: {"name":"Offset","text":"The position in the data fork where the identifying bytes start; 0 is the first byte.","at":["#rlOffset"]},
  ruleAdd: {"name":"Add or update rule","text":"Adds this rule to the list or updates the rule being edited. Press Save Rules afterward to write your changes to disk.","at":["#ruleAddBtn"]},
  tabArchive: {"name":"archive.org","text":"Search Internet Archive, see the files in an item, and download a file to this share. An administrator must turn this on.","at":["#openArchive"]},
  iaAccount: {"name":"Refresh Internet Archive account","text":"Checks whether this server has Internet Archive credentials. Your keys stay on the server.","at":["#iaRefresh"]},
  a2LookupQ: {"name":"Apple II type search","text":"Search the built-in Apple II ProDOS and DOS 3.3 file type catalog by hex code, short mnemonic, or description.","at":["#a2LookupQ"]},
  a2LookupPlat: {"name":"Apple II platform filter","text":"Limit results to ProDOS or DOS 3.3 file types, or show both.","at":["#a2LookupPlat"]},
  iaQuery: {"name":"Search archive.org","text":"Searches for the exact words you enter as a phrase. Internet Archive receives a search only when you press Search or change the results page.","at":["#iaQuery"]},
  iaConnector: {"name":"Archive source","text":"Choose which enabled archive connector to search or browse: Internet Archive, the Apple II Documentation Project, or Apple II Diskware.","at":["#iaConnector"]},
  iaBrowseBtn: {"name":"Browse folders","text":"Browse folders starting at the top level of the selected archive connector.","at":["#iaBrowseBtn"]},
  iaScope: {"name":"Search in","text":"Software finds programs and games. All media also finds books, pictures, audio, video, and other items.","at":["#iaScope"]},
  iaSearch: {"name":"Search","text":"Shows the first page of results from Internet Archive. Recent searches may use saved results.","at":["#iaSearchBtn"]},
  iaPrev: {"name":"Previous results","text":"Shows the previous page of the search you started.","at":["#iaPrev"]},
  iaNext: {"name":"Next results","text":"Loads the next page of the search you started.","at":["#iaNext"]},
  iaBack: {"name":"Back to results","text":"Returns to your search results without searching again.","at":["#iaBack"]},
  iaItem: {"name":"Item details","text":"Shows information from Internet Archive and a link to the original item. Check the license there before using a file.","at":["#iaItemTitle"]},
  iaDir: {"name":"Destination folder","text":"Enter an existing folder inside the share, such as Games, or leave this empty to save to the share root.","at":["#iaDir"]},
  iaChooseDir: {"name":"Choose folder","text":"Browse the folders on this share and select where to save the file.","at":["#iaChooseDir","#iaPickerUse"]},
  iaPickerNav: {"name":"Browse destination folders","text":"Up opens the parent folder, and Share root opens the top folder of the share.","at":["#iaPickerUp"]},
  iaName: {"name":"Save as","text":"The name to use for the file on this share. Change it to keep both files if this name already exists.","at":["#iaName"]},
  iaUnpack: {"name":"Auto-unpack for archive.org","text":"After downloading, unpacks an archive or Mac transfer file and keeps the original. Leave this off for plain files.","at":["#iaUnpack"]},
  iaFix: {"name":"Auto-fix for archive.org","text":"After downloading, fills in missing Type and Creator codes and repairs icon flags. Existing Type and Creator codes are kept.","at":["#iaFix"]},
  iaAnonymous: {"name":"Download without my account","text":"Downloads this file without sending your Internet Archive credentials. The site's default limits apply.","at":["#iaAnonymous"]},
  iaDownload: {"name":"Download to share","text":"Downloads the chosen file to the destination folder on this server. If a file with that name exists, it stops and asks what to do.","at":["#iaDownloadBtn"]},
  iaCancel: {"name":"Cancel selection","text":"Closes the download options without downloading a file.","at":["#iaDownloadCancel"]},
  iaKeep: {"name":"Keep existing file","text":"Stops here and leaves the file already on the share as it is.","at":["#iaKeep"]},
  iaRename: {"name":"Use another name","text":"Lets you enter a different name, so the existing file and the new download can both be saved.","at":["#iaRename"]},
  iaReplace: {"name":"Replace existing file","text":"Downloads this file and overwrites the existing file with the same name. With Auto-unpack on, it can also overwrite unpacked files.","at":["#iaReplace"]},
  iaOpenSaved: {"name":"Open in Share Browser","text":"Opens the folder where the downloaded file was saved.","at":["#iaOpenSaved"]},
  iaFilter: {"name":"Filter files","text":"Narrows this item's file list by name or format. It doesn't send a request to Internet Archive.","at":["#iaFilter"]},
  iaDerived: {"name":"Derived and metadata files","text":"Shows extra copies that Internet Archive made, along with its metadata files. These are usually hidden.","at":["#iaDerived"]},
  iaFiles: {"name":"Files","text":"Choose a file to save it to the share. Files that Internet Archive doesn't allow you to download can't be chosen.","at":[{"sel":"#iaItemBody h3","text":["Files"]}]},
  iaFilePaging: {"name":"File list pages","text":"Shows the previous or next 50 files from this item without loading the item again.","at":["#iaFilesPrev"]},
  showSidecars: {"name":"Show hidden metadata files","text":"Shows the companion files, named ._* or kept in an .AppleDouble folder, that older copies use to store a Mac file's hidden information. They are hidden by default.","at":["#showSidecars"]},
  fixFolderPath: {"name":"Folder to fix","text":"The folder to check for files with missing Type and Creator codes, including its subfolders. Leave it empty to check all files.","at":["#fixFolderPath"]},
  fixFolderForce: {"name":"Also redo files that already have codes","text":"Also replaces Type and Creator codes that are already set when a rule suggests different ones. Leave this off to only fill in missing codes.","at":["#fixFolderForce"]},
  addDest: {"name":"Save new files in","text":"Uploaded and downloaded files are saved in this folder. Choose folder to pick another one.","at":["#addChangeDest"]},
  iaProgress: {"name":"Download progress","text":"ResFork is downloading the file and will check it before saving. This page doesn't receive a percentage from the server.","at":["#iaProgress"]},
  finderComment: {"name":"Finder comment","text":"The Get Info comment stored in Classic Mac metadata for this file or folder (up to 200 bytes). Leave blank and save to clear it.","at":["#finderComment"]},
  hfsEditSrc: {"name":"Source file on share","text":"Path of a file on this share to copy into the Classic HFS disk image, keeping its data fork, resource fork, and Finder info.","at":["#hfsEditSrc"]},
  hfsEditDst: {"name":"Path in image","text":"Destination path inside the disk image (such as Apps/Read Me). Leave empty to place the file at the volume root with its original name.","at":["#hfsEditDst"]},
  hfsEditOverwrite: {"name":"Overwrite existing file in image","text":"When checked, replaces an existing file at the destination path inside the disk image instead of failing.","at":["#hfsEditOverwrite"]},
  hfsEditMkdir: {"name":"New folder in image","text":"Path of a folder to create inside the Classic HFS disk image (such as Apps/Utilities). Missing parent folders are created automatically.","at":["#hfsEditMkdir"]},
};

(() => {
  "use strict";
  const popup = document.createElement("div");
  popup.id = "resfork-info-popup";
  popup.className = "info-popup";
  popup.setAttribute("role", "dialog");
  popup.setAttribute("aria-labelledby", "resfork-info-title");
  popup.setAttribute("aria-describedby", "resfork-info-text");
  popup.tabIndex = -1;
  popup.hidden = true;

  const bar = document.createElement("div");
  bar.className = "info-popup-head";
  const title = document.createElement("strong");
  title.id = "resfork-info-title";
  const close = document.createElement("button");
  close.type = "button";
  close.className = "info-close";
  close.setAttribute("aria-label", "Close description");
  close.textContent = "×";
  const body = document.createElement("p");
  body.id = "resfork-info-text";
  bar.append(title, close);
  popup.append(bar, body);
  document.body.append(popup);

  let active = null;
  let focusedSlot = null;

  function ownText(el) {
    return Array.from(el.childNodes)
      .filter(n => !(n.nodeType === 1 && n.classList.contains("info-btn")))
      .map(n => n.textContent).join("").trim();
  }

  function attach(anchor, key, slot) {
    if (anchor.matches("input, select, textarea")) anchor = anchor.closest("label") || anchor;
    const inside = anchor.matches("h2, th, .k");
    const btn = document.createElement("button");
    btn.type = "button";
    btn.className = "info-btn";
    btn.dataset.info = key;
    btn.dataset.slot = slot;
    btn.setAttribute("aria-label", "About " + INFO[key].name);
    btn.setAttribute("aria-expanded", "false");
    btn.setAttribute("aria-controls", popup.id);
    const glyph = document.createElement("span");
    glyph.className = "info-glyph";
    glyph.setAttribute("aria-hidden", "true");
    btn.append(glyph);

    if (inside) {
      anchor.append(btn);
    } else if (key === "crumbs") {
      anchor.append(btn);
    } else {
      const pair = document.createElement("span");
      pair.className = "info-pair";
      if (anchor.id === "fetchUrl" || anchor.matches("#tab-archive .ia-field")) pair.classList.add("info-pair-grow");
      if (anchor.matches("#tab-archive .ia-field")) pair.classList.add("ia-grow");
      anchor.before(pair);
      pair.append(anchor, btn);
      pair.hidden = anchor.hidden;
    }
    return btn;
  }

  function decorate() {
    for (const [key, item] of Object.entries(INFO)) {
      item.at.forEach((target, ti) => {
        const sel = typeof target === "string" ? target : target.sel;
        document.querySelectorAll(sel).forEach((el, ei) => {
          if (typeof target !== "string" && !target.text.includes(ownText(el))) return;
          const slot = key + "-" + ti + "-" + (typeof target === "string" ? ei : 0);
          const anchor = el.matches("input, select, textarea") ? (el.closest("label") || el) : el;
          const inside = anchor.matches("h2, th, .k");
          let present = false;
          if (inside || key === "crumbs") {
            present = Array.from(anchor.children).some(c => c.matches(".info-btn") && c.dataset.info === key);
          } else {
            present = !!(anchor.parentElement && anchor.parentElement.classList.contains("info-pair") &&
              anchor.parentElement.querySelector(".info-btn"));
          }
          if (!present) {
            attach(anchor, key, slot);
          }
        });
      });
    }
    document.querySelectorAll(".info-pair").forEach(pair => {
      const hidden = pair.firstElementChild.hidden;
      if (pair.hidden !== hidden) pair.hidden = hidden;
    });
    if (active && !active.isConnected) {
      const replacement = document.querySelector('.info-btn[data-slot="' + active.dataset.slot + '"]');
      if (replacement) {
        active = replacement;
        active.setAttribute("aria-expanded", "true");
        active.setAttribute("aria-describedby", body.id);
      } else {
        closeInfo(false);
      }
    }
    if (active && (!active.getClientRects().length || active.closest("[hidden]"))) closeInfo(false);
    if (focusedSlot) {
      const current = document.querySelector('.info-btn[data-slot="' + focusedSlot + '"]');
      if (current && document.activeElement === document.body) current.focus({preventScroll: true});
    }
    if (active) position();
  }

  function position() {
    if (!active) return;
    const m = 10, gap = 6;
    const vw = document.documentElement.clientWidth;
    const vv = window.visualViewport;
    const vh = vv ? vv.height : window.innerHeight;
    const topLimit = vv ? vv.offsetTop : 0;
    const r = active.getBoundingClientRect();
    popup.style.maxWidth = Math.max(0, vw - 2 * m) + "px";
    popup.style.maxHeight = Math.max(0, vh - 2 * m) + "px";
    const w = popup.offsetWidth;
    const h = popup.offsetHeight;
    const left = Math.min(Math.max(m, r.left + r.width / 2 - w / 2), Math.max(m, vw - w - m));
    const below = topLimit + vh - m - (r.bottom + gap);
    const above = r.top - gap - (topLimit + m);
    let top;
    if (h <= below) top = r.bottom + gap;
    else if (h <= above) top = r.top - gap - h;
    else {
      const space = Math.max(below, above);
      if (space >= 100) {
        popup.style.maxHeight = space + "px";
        top = below >= above ? r.bottom + gap : r.top - gap - popup.offsetHeight;
      } else {
        top = topLimit + Math.max(m, (vh - h) / 2);
      }
    }
    popup.style.left = left + "px";
    popup.style.top = Math.max(topLimit + m, Math.min(top, topLimit + vh - m - popup.offsetHeight)) + "px";
  }

  function closeInfo(restoreFocus) {
    const prev = active;
    active = null;
    popup.hidden = true;
    if (prev) {
      prev.setAttribute("aria-expanded", "false");
      prev.removeAttribute("aria-describedby");
      if (restoreFocus && prev.isConnected) prev.focus({preventScroll: true});
    }
  }

  function openInfo(btn) {
    closeInfo(false);
    const item = INFO[btn.dataset.info];
    if (!item) return;
    active = btn;
    title.textContent = item.name;
    body.textContent = item.text;
    popup.hidden = false;
    btn.setAttribute("aria-expanded", "true");
    btn.setAttribute("aria-describedby", body.id);
    position();
  }

  close.addEventListener("click", () => closeInfo(true));

  document.addEventListener("pointerdown", ev => {
    if (!active) return;
    if (popup.contains(ev.target) || active.contains(ev.target)) return;
    const other = ev.target instanceof Element && ev.target.closest(".info-btn");
    if (!other) closeInfo(false);
  }, true);

  document.addEventListener("click", ev => {
    const target = ev.target instanceof Element ? ev.target : null;
    const btn = target && target.closest(".info-btn");
    if (btn) {
      ev.preventDefault();
      ev.stopPropagation();
      if (active === btn) closeInfo(false);
      else openInfo(btn);
      return;
    }
    if (active && !popup.contains(ev.target)) closeInfo(false);
  }, true);

  document.addEventListener("keydown", ev => {
    if (ev.key === "Escape" && active) {
      ev.preventDefault();
      closeInfo(true);
    }
  });

  document.addEventListener("focusin", ev => {
    const target = ev.target instanceof Element ? ev.target : null;
    const btn = target && target.closest(".info-btn");
    focusedSlot = btn ? btn.dataset.slot : null;
    if (active && !active.contains(ev.target) && !popup.contains(ev.target)) closeInfo(false);
  });
  document.addEventListener("focusout", ev => {
    if (ev.target instanceof Element && ev.target === active && ev.relatedTarget) focusedSlot = null;
  });
  document.addEventListener("pointerdown", ev => {
    if (!(ev.target instanceof Element && ev.target.closest(".info-btn"))) focusedSlot = null;
  }, true);

  window.addEventListener("resize", position);
  window.addEventListener("scroll", () => {
    if (!active) return;
    const r = active.getBoundingClientRect();
    if (r.bottom < 0 || r.top > window.innerHeight) closeInfo(false);
    else position();
  }, true);
  if (window.visualViewport) {
    window.visualViewport.addEventListener("resize", position);
    window.visualViewport.addEventListener("scroll", position);
  }

  decorate();
  const observer = new MutationObserver(records => {
    const relevant = records.some(r => {
      if (popup.contains(r.target)) return false;
      if (r.type === "attributes") return r.attributeName === "hidden" && r.target !== popup;
      return true;
    });
    if (relevant) decorate();
  });
  observer.observe(document.body, {childList: true, subtree: true, attributes: true, attributeFilter: ["hidden"]});
})();

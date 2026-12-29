# Netatalk and Samba setup

Netatalk 4 and Samba `vfs_fruit` can share the same extended attributes. Configure both servers to use them, and use ResFork's `xattr` backend.

## Samba

Add this share to `smb.conf`:

```ini
[mac]
   path = /srv/mac
   vfs objects = catia fruit streams_xattr
   fruit:metadata = netatalk
   fruit:resource = xattr
   ea support = yes
```

Check the configuration with `testparm`, then reload Samba.

## Netatalk 4

Add this volume to `afp.conf`:

```ini
[mac]
   path = /srv/mac
   ea = sys
```

Restart Netatalk after changing its configuration. All three services need read and write access to the same folder and its user extended attributes.

## Migrate from Netatalk 2

Back up the share first. Make sure your backup preserves extended attributes.

```sh
resfork audit -r /srv/mac
resfork migrate --from auto --to xattr --dry-run -r /srv/mac
resfork migrate --from auto --to xattr -r /srv/mac
resfork inspect -r /srv/mac
```

The migration above keeps the original sidecars. While both copies exist, `audit` reports `duplicate_metadata`, and ResFork reads the xattrs.

After you've checked the result, you can remove the migrated sidecars by running the migration again with `--cleanup`. To do it in one step, add `--cleanup` to the first real migration. Either way, back up first.

If some resource forks are too large for xattrs, those files fail to migrate and their source sidecars remain. See [Troubleshooting](troubleshooting.md).

## Move between sidecar styles

```sh
resfork migrate --from dotunderscore --to appledouble -r /srv/mac
resfork migrate --from appledouble --to dotunderscore -r /srv/mac
```

## File systems without extended attributes

If your share is on a file system without user extended attributes, use a sidecar backend. For automated imports:

```sh
resfork serve --root /srv/mac --watch /srv/mac/incoming --backend dotunderscore
```

For manual unpacking:

```sh
resfork unpack --backend appledouble --sidecar-style appledouble Game.bin
```

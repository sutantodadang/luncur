# Volumes

Attach persistent disk storage to an app so data survives redeploys and pod
restarts — for things like uploaded files, SQLite databases, or a local
cache directory that shouldn't reset every deploy.

## Add a volume

```sh
luncur volume add myapp /data --project myproj --size 5              # 5GB PVC mounted at /data
luncur volume add myapp /var/cache --project myproj --size 1 --name cache
```

Volumes attach a `ReadWriteOnce` PersistentVolumeClaim (K3s local-path by
default) to a `web` or `worker` app — `cron` apps don't take volumes. The
name defaults to the last path segment; size is 1–1000 GB.

## Edit in place

The Data tab has an **edit** form per volume to change its mount path or size
without detaching it. The API equivalent is:

```sh
PATCH /v1/projects/<project>/apps/<app>/volumes/<name>  {"path":"/var/lib/postgresql/data"}
```

Changing the path keeps the same PVC and applies the Deployment once. If a
live apply or PVC check fails, the error is returned and the volume row is
rolled back.

## List and remove volumes

```sh
luncur volume list myapp --project myproj                            # NAME, PATH, SIZE
luncur volume remove myapp cache --project myproj                    # detach; PVC + data kept
luncur volume remove myapp cache --project myproj --purge            # detach AND delete the PVC
```

The app page in the web UI has a matching Volumes section (add form, per-row
edit and remove with a "purge data" checkbox), hidden for cron apps. Removing
a volume immediately redeploys the app without the mount, so data the app
stored outside the volume is lost even without purge.

## Constraints to know before you add one

!!! warning
    - **Mount path matters.** Use the app image's real data directory (for
      Postgres, `PGDATA` is usually `/var/lib/postgresql/data`). Data written
      outside the mounted volume lives in the container layer and is lost when
      the pod is recreated.
    - **Existing PVCs cannot be resized.** Local-path PVCs do not support
      resize; reusing a volume name or editing a volume with a different size
      is refused. Use the same size, or back up and remove with `--purge`
      before adding a different size.
    - **Max 1 replica.** RWO local-path storage binds to one node/pod. Adding a
      volume to an app running more than one replica is refused (409), as is
      scaling a volumed app above 1.
    - **Brief downtime per deploy.** A volumed app's Deployment uses the
      `Recreate` strategy (the old pod must release the volume before the new
      one can mount it), so every deploy stops the app for a few seconds.
    - **Not in backups.** `luncur backup` snapshots luncur's own state and addon
      dumps — app volume data is *not* included. Back up volume contents
      yourself if they matter.
    - **Never deleted implicitly.** `volume remove` only detaches; the PVC and
      its data survive until you pass `--purge`. Destroying an app also leaves
      its PVCs behind — run `volume remove --purge` first, or clean up later
      with `kubectl delete pvc -n <namespace> <app>-<volume>`.

**Related:** [Deploying](deploying.md) · [Addons](addons.md) ·
[Backups & restore](backups.md)

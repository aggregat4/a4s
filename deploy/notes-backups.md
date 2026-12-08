# Notes backups and restore

Notes keeps every user's notes in one SQLite database,
`/opt/a4services/notes/data/notes.db`. Backups are pulled from outside with
the other services' ([README.md](README.md#backups)): the backup streamer
runs `notes backup`, below, and the home machine keeps the result. Nothing on
the server schedules a backup.

## Taking a backup

Copy the database with SQLite's backup, never as a file: the server keeps
writing to it, and its latest changes may still be in `notes.db-wal`.
`sqlite3 notes.db ".backup ..."` works, and so does the server's own command:

```bash
sudo install -d -o a4-notes -g a4-notes -m 0700 /opt/a4services/notes/backup
sudo -u a4-notes NOTES_DB_PATH=/opt/a4services/notes/data/notes.db \
  /opt/a4services/notes/current/notes backup /opt/a4services/notes/backup
```

`notes backup` writes a consistent copy while the server keeps serving,
checks it, and writes every user's notes as Markdown from that copy. The
export is a fallback that a person can read and that opens in Obsidian:

```text
/opt/a4services/notes/backup/   0700 a4-notes:a4-notes
├── notes.db                    the database copy
└── export/<user>/              one folder per user (their OIDC subject),
                                one Markdown file per note; Trash in .trash
```

Each run replaces the previous one, so the home server's job can run it over
SSH and then copy the folder down.

## Restoring

Restore when the database is lost or damaged, or holds a change that must be
undone.

**What a restore loses.** The server loses everything it stored after the
backup, including edits it had already confirmed to a device. Every device
that still holds such edits sends them back the next time it syncs
(notes-spec §5.8), so in practice little is lost. Edits that reached the
server after the backup and that no remaining device holds are lost for
good: edits made on a device that is gone, or whose browser storage was
cleared, before it synced again. A note purged after the backup comes back
if a device still has it.

1. Stop the server:

   ```bash
   sudo systemctl stop notes.service
   ```

2. Keep a copy of the current database. Move it away **with** its `-wal` and
   `-shm` files: a write-ahead log left next to the restored database would
   be applied to it.

   ```bash
   keep=/opt/a4services/backups/notes-before-restore-$(date +%Y%m%dT%H%M%S)
   sudo install -d -o root -g root -m 0700 "$keep"
   sudo sh -c "mv /opt/a4services/notes/data/notes.db* '$keep'/"
   ```

3. Copy the backup from the home server to the server, for example to
   `/root/notes-restore.db`, check it, and put it in place:

   ```bash
   sudo sqlite3 /root/notes-restore.db 'PRAGMA integrity_check;'
   sudo install -o a4-notes -g a4-notes -m 0600 \
     /root/notes-restore.db /opt/a4services/notes/data/notes.db
   sudo rm /root/notes-restore.db
   ```

4. Give every user a new server generation. **Do not skip this.** Without
   it, devices take the restored database for the one they knew: they never
   send back what it lacks, and they skip whatever is stored under the
   sequence numbers that the server hands out again. It also revokes every
   share token, as the backup may hold tokens revoked since it was taken.

   ```bash
   sudo -u a4-notes NOTES_DB_PATH=/opt/a4services/notes/data/notes.db \
     /opt/a4services/notes/current/notes new-generations
   ```

5. Start the server and check that it answers:

   ```bash
   sudo systemctl start notes.service
   curl -fsS http://127.0.0.1:9086/healthz
   ```

6. Open Notes on every device that was used since the backup and let it
   sync. Each says that the server was restored and sends back its notes.
   Nothing needs to be done on the device, except on an iPhone or iPad that
   shares through the Shortcut: make it a new share token in Settings and
   paste it into the Shortcut.

7. Once the devices have synced, take a backup, so the recovered edits are
   in one.

Keep the copy from step 2 until the restored server is known to be good.

**If no database backup can be used**, the Markdown export of an earlier
backup can be imported again through Notes' Obsidian import, as new notes.

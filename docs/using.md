# Using FlareFS

How to mount a **Volume** from a FlareFS server and work with its files, on Linux and Windows. Your operator runs the server, as [deploying.md](deploying.md) describes, and gives you its address and the **Volume** IDs you may use. Terms in bold are in the repo's [GLOSSARY.md](../GLOSSARY.md).

FlareFS is in beta, released as 0.x pre-releases. A 0.x release can still make breaking changes, which can alter commands, settings and the server's config, so keep copies of anything that matters. The client and server needn't be upgraded at the same moment: [Which versions work together](operating.md#which-versions-work-together) says which do.

## Installing

On **Debian and Ubuntu**, on amd64 or arm64, install the client from the apt repository, which gets each release from v0.11.0 on:

```sh
sudo install -d -m 755 /etc/apt/keyrings
sudo curl -fsSL https://raw.githubusercontent.com/andrewheberle/flarefs/main/client/packaging/linux/flarefs-apt.asc -o /etc/apt/keyrings/flarefs.asc
sudo chmod 644 /etc/apt/keyrings/flarefs.asc
echo "deb [signed-by=/etc/apt/keyrings/flarefs.asc] https://packages.hebs.net.au/flarefs stable main" |
  sudo tee /etc/apt/sources.list.d/flarefs.list
sudo apt update
sudo apt install flarefs
```

The key comes from this repo, not from the server that has the packages. It goes in a file of its own, and `signed-by` has apt accept it for this repository only. After that, `sudo apt update && sudo apt upgrade` moves to each new release. The repository lists only the newest version: for an older one, download its `.deb`. If `apt update` says "Hash Sum mismatch", a release is being published: run it again a minute later.

**An upgrade doesn't change a mount that's running.** It goes on with the old version until you restart it, so do that once nothing on it is in use:

```sh
# Mounts with the flarefs@ user unit
systemctl --user daemon-reload
systemctl --user restart flarefs@<volume ID>
# Mounts with the flarefs-service@ system unit
sudo systemctl restart flarefs-service@<volume ID>
```

Stop a mount you started by hand, and run `flarefs mount` again.

You can still install the client from a release's downloads instead, as the repo's [README.md](../README.md#installing) describes:

- **Linux:** the `.deb` or `.rpm`, which installs `/usr/bin/flarefs`, FUSE 3 and the systemd units below, or the `.tar.gz` with FUSE 3 installed yourself (`/dev/fuse` and `fusermount3`), which has the units in `contrib/systemd`.
- **Windows:** [WinFsp](https://winfsp.dev) first, then the `.msi`. WinFsp - Windows File System Proxy, Copyright (C) Bill Zissimopoulos, https://github.com/winfsp/winfsp

`flarefs version` prints the version you have.

## Signing in

Sign in once on each machine:

```sh
flarefs login https://flarefs.example.com
```

Use the server's address, not the web app's hostname, which only browsers sign in on. `login` refuses a server that would have you sign in at another address. `login` opens your browser at the server's sign-in, which asks you to confirm that you ran `flarefs login`, each time. **Continue** goes on to your organisation's identity provider, after a page that says so for 2 seconds, and **Cancel** ends the sign-in. When the page says the sign-in is done, `login` stores it and makes that server your default. With `--no-default`, it isn't made the default.

- **No browser on this machine** (on Linux, no `DISPLAY` or `WAYLAND_DISPLAY`), or with `--no-browser`: `login` prints an address. Open it in a browser elsewhere, choose **Continue**, sign in, and paste the address the browser ends on into the `flarefs login` you started, even if that page says it can't connect. The same works if no browser appeared when one should have.
- **Where it's kept:** in Windows Credential Manager, as `flarefs:<server-url>`. On Linux, it's in `credentials.json` in the config folder, readable only by you.
- **It belongs to you on this machine:** sign in once for each server, and all your mounts of it use that sign-in, whatever their `--cache-dir`. It doesn't work if it's copied to another machine.

**The address has to start with `https://`,** here and in every other command and the config file. Over `http://`, anyone on the way could read your credentials and files, so the client refuses it, with exit status 78 and nothing sent. The one exception is a server on this machine, at `localhost`, `127.0.0.1` or `[::1]`, for developing FlareFS. To reach a `wrangler dev` on another machine, tunnel to it with `ssh -L 8787:127.0.0.1:8787 <host>`, and use `http://127.0.0.1:8787`.

If you used an `http://` address on another machine with an earlier version, treat that credential as read by someone else:

1. Remove the old sign-in with `flarefs logout http://<server>`. That doesn't revoke it, as it would have to be sent over `http://` again.
2. Change any `http://` address in the [config file](#options-and-the-config-file), then run `flarefs login https://<server>`.
3. Ask your operator to revoke the old **Grant**. For a **Service account**, ask for a new key instead, and for the old one to be revoked.

Mounts renew the sign-in by themselves while you have access. If the server stops renewing it, because the operator revoked it or your account was disabled, the mount stays up, **Signed out**, and its log says to run `flarefs login <server-url>`:

- Everything on it is refused with access denied ("Permission denied" on Linux), including files you read a moment ago or have open. On Linux, reading a file that was already open can say "Input/output error" instead, and a program that has a file on it mapped in memory, such as one run from it, can crash. Only the drive or mountpoint itself still shows, so it can still be mapped, but it can't be listed.
- After you sign in again, the mount goes on by itself, with no need to mount it again. It looks for a new sign-in when something uses it, at most once every 5 seconds, so the first try or two may still be refused. Somebody else can sign in instead, and the mount is then theirs.
- Changes a program couldn't save stay on your machine, and the mount saves them once you've signed in again, even if you've closed the file. If another machine changed the file meanwhile, or has it open for writing, they go to a **Conflicted copy**. If the client stops first, the next mount saves them as a **Recovered copy**. If the mount can't save them, such as when the **Volume** is full, they stay on your machine: once that's put right, save the file again, or restart the mount to have them saved as a **Recovered copy**.
- Anything a program writes while the mount is **Signed out** is refused. So changes a program made to a file it has mapped in memory can be lost, even those from before the sign-in ended, if it hadn't flushed them, and it may not be told.

A mount started with a sign-in the server refuses to renew comes up **Signed out** too. If the server renews the sign-in and still doesn't accept it, the mount exits, saying so. With no sign-in stored at all, it exits at once, saying to run `flarefs login`.

If the server turns a running mount away while your sign-in is still good, the mount stays up with **No access**, and its log says `no access`, with the server's reason. That's usually because you're no longer on the **Volume**'s list of users, so ask your operator, as signing in again doesn't help. Meanwhile, the mount behaves as a **Signed out** one does (above): everything on it is refused, and changes that couldn't be saved stay on your machine. Once the server lets you in again, the mount goes on by itself, and saves them. It asks the server when something uses it, at most once a minute, so it can take a minute. If you signed in as the wrong person, run `flarefs login` again as the right one.

If a mount can't renew its sign-in, because it can't reach the server or the server can't reach your identity provider, you can go on reading what it has cached, until 24 hours after the sign-in expired. That's about a day after the trouble began, as a sign-in lasts an hour and is renewed while you use the mount. From then on everything on it fails, writes to files you have open included, with "Input/output error" on Linux and an unexpected network error on Windows, and the log says that the sign-in expired. You don't need to sign in again: once the sign-in can be renewed, the mount goes on by itself, and saves the changes it had already taken from programs but couldn't save since. Anything a program tried to write after the 24 hours was refused, and the mount doesn't have it, so save it again from that program before you close it. A mount with a [service key](#scripts-ci-and-servers-a-service-key) has no such limit.

`flarefs logout <server-url>` revokes the sign-in at the server and removes it. Mounts on this machine that use it stay up, **Signed out**, until you run `flarefs login` again. If the server can't be reached, the sign-in is still removed, with an error saying it wasn't revoked: mounts then go on until they next have to renew it, for up to an hour, and the sign-in itself lasts until it's unused for 30 days, or your operator revokes it.

## Mounting

```sh
flarefs mount <volume ID> <mountpoint>
flarefs mount <server-url> <volume ID> <mountpoint>    # a server other than the default
```

On **Linux**, the mountpoint is a folder. The mount runs until Ctrl-C or `fusermount -u <mountpoint>`. Ctrl-C can't unmount while files on the **Volume** are in use, or it's a program's current folder: the mount then stays, tries again every 2 s, and ends once nothing uses it. Until then it still follows your sign-in: if that ends, run `flarefs login`, and programs can save the files they have open.

To keep a **Volume** mounted as a systemd user service, use the `flarefs@` user unit, which the `.deb` and `.rpm` install ([client/contrib/systemd](../client/contrib/systemd/flarefs@.service) has its source and install steps): `systemctl --user enable --now flarefs@<volume ID>`. It runs one instance per **Volume**, mounted on `~/FlareFS/<volume ID>`, with the server and sign-in from `flarefs login` and other options from the config file. Change it with `systemctl --user edit`, not by editing the file. An upgrade doesn't restart a running instance: run `systemctl --user daemon-reload`, then restart it.

On **Windows**, the mountpoint is a free drive letter, such as `X:`. The **Volume** shows there and as `\\flarefs\<volume ID>`. The mount runs until Ctrl-C, which unmounts it even while files are open. Each process mounts one **Volume**, so run the client again for another.

To map **Volumes** with "Map network drive" instead, and have them come back at each sign-in, see [client/contrib/windows](../client/contrib/windows/README.md). The MSI already registers the client for it. Such a mount logs to `logs\<volume ID>.log` under the cache folder. Each mount on a machine needs its own UNC name, so a second mount of the same **Volume** takes `--unc-name <name>` and shows as `\\flarefs\<name>`. It needs a cache folder of its own too, as below.

On either system, **a second mount of the same Volume on one machine needs its own `--cache-dir`**, as two can't share its cache and **Working copies**: without one, it fails to start. Both use the same sign-in. Mounts of different **Volumes** can share a cache folder.

Changes made on other machines show within about a second.

## Scripts, CI and servers: a service key

A job with no person to sign in, such as a CI run or a script, mounts with a **Service account**'s key instead, which your operator issues ([operating.md](operating.md#service-accounts)). The key starts `flarefs_sa_` and names the account's **Device**, so every run, on any machine, is that **Device**, and a fresh CI runner doesn't make a new one each time.

- Give the key in the `FLAREFS_SERVICE_KEY` environment variable, or in a file with `--service-key-file`. Never give it as an option's value on the command line, where other users can see it. `flarefs login` doesn't store keys.
- **Let only the account that uses the key file read it.** If every account on the machine can, the client logs a warning, once a run for each file, with the commands that fix it, and carries on. It does the same for `--master-key-file` and `flarefs repair --admin-token-file`.
  - On Linux, that's a file others can read, such as one with mode 0644 or 0444. `chmod o= <file>` takes that away. Access for the file's group, such as 0440 or 0640, gets no warning.
  - On Windows, that's a file whose access list lets Everyone, Authenticated Users or Users read it. `icacls <file> /inheritance:d`, then `icacls <file> /remove:g *S-1-1-0 *S-1-5-11 *S-1-5-32-545`, takes that away, by their SIDs. Run them as two commands, as in one, `icacls` leaves the access the file has from its folder. If the account that uses the file could read it only as one of those, give it access of its own first, with `icacls <file> /grant <account>:R`.
  - In a container, a Secret or a file often has mode 0444 or 0644 by default. The warning does no harm there if nobody else can run anything in the container. To be rid of it, set the mode, such as with `defaultMode: 0440` in Kubernetes. The container's user then needs the file's group to read it: a pod that doesn't run as root needs an `fsGroup`, as in the example in [operating.md](operating.md#scheduling-backups).
- `mount`, `history`, `holders` and `restore --to-volume` all take it, before a sign-in `flarefs login` stored.
- Its cache goes in `flarefs/service/<device ID>` under the user cache folder, apart from a person's, unless `--cache-dir` on the command line names another. A `cache-dir` in the config file, which is a person's, doesn't apply.
- When the server refuses the key, because it was revoked or has expired, or the account lacks the `client` scope, the command exits with status 77 and says to ask for a new key.
- A running mount whose key is revoked learns of it within seconds, or once it can reach the server again. One whose key expires learns of it the next time something uses the mount. While it can't reach the server, it goes on answering from its cache, with no limit. Once the key is refused:
  - Everything on it is refused with access denied, files already open included. On Linux, reading a file that was already open can say "Input/output error" instead. Only the drive or mountpoint itself still shows, with its size and free space.
  - It unmounts and exits with status 77. On Linux it can't unmount while files on it are in use, or it's a program's current folder, so it stays, refusing everything, until nothing uses it, and then ends by itself.
  - Changes it couldn't save stay on the machine. The next mount with a working key of the same account, and the same `--cache-dir`, saves them as **Recovered copies**.
  - Changes a program made to a file it has mapped in memory can be lost if it hadn't flushed them, and it may not be told.
- A key just issued can be refused for a minute or so in other parts of Cloudflare's network, until they see it. A mount that starts in that time exits with status 77: start it again a minute later.

In a CI job, with the key in the CI system's secrets:

```sh
export FLAREFS_SERVICE_KEY="$FLAREFS_SERVICE_KEY_SECRET"
mkdir -p /tmp/builds
flarefs mount https://flarefs.example.com builds /tmp/builds &
mount_pid=$!
# Wait up to a minute for the Volume, giving up if the mount exits.
for _ in $(seq 60); do
  mountpoint -q /tmp/builds && break
  kill -0 "$mount_pid" 2>/dev/null || { wait "$mount_pid"; exit; }
  sleep 1
done
mountpoint -q /tmp/builds || { echo "not mounted after 60 s" >&2; exit 1; }
cp -r dist /tmp/builds/
status=$?
# Unmounting fails while files on the Volume are in use: then detach the
# mount rather than wait for it, and fail the job.
if fusermount3 -u /tmp/builds; then
  wait "$mount_pid"
  mount_status=$?
  [ "$status" -ne 0 ] || status=$mount_status
else
  echo "/tmp/builds is in use: detaching it" >&2
  fusermount3 -u -z /tmp/builds
  [ "$status" -ne 0 ] || status=1
fi
exit "$status"
```

To keep a **Volume** mounted on a server, use the `flarefs-service@` system unit, which the `.deb` and `.rpm` install ([client/contrib/systemd](../client/contrib/systemd/flarefs-service@.service) has its source and install steps). It reads the key with systemd's `LoadCredential=`, so the key stays out of the unit and its environment, and doesn't restart a mount whose key was refused. Set the server with `systemctl edit`, as `FLAREFS_SERVER`: the unit has no default, and fails at once without one.

## Options and the config file

| Option | What it does |
|---|---|
| `--cache-dir` | Where the cache and **Working copies** live. The default is `flarefs` under your user cache folder. Two mounts of the same **Volume** can't share one. |
| `--cache-size` | The most file content kept on disk for each **Volume**. The default is `10Gi`. The least recently read content goes first. If the disk fills up before that, content is removed to make room, down to 64 MiB. |
| `--log-level` | How much to log. |
| `--log-file <path>` | Append the log to a file instead of standard error. At 10 MiB, the file moves to `<path>.1`, replacing any older one. |
| `--reconnect-timeout` | How long to wait for the server after the connection drops, or when a mount starts. The default is 30 s. |
| `--unc-name` | On Windows, the name the mount shows under `\\flarefs\`. |
| `--trace`, `--trace-file`, `--metrics`, `--metrics-addr`, `--logs` | Diagnostics: see "Diagnostics" below. |
| `--ignore-device-settings` | Apply none of the telemetry settings the **Volume** gives this machine: see "Diagnostics" below. |

`flarefs mount --help` lists every option.

The config file saves you from repeating them. It's `config.json` in the config folder: `%AppData%\flarefs` on Windows, and `~/.config/flarefs` on Linux (`$XDG_CONFIG_HOME/flarefs` if that's set). It holds the default server, and an optional section per **Volume** ID, with that **Volume**'s server and any of the options `cache-dir`, `cache-size`, `log-level`, `log-file`, `reconnect-timeout`, `unc-name`, `trace`, `trace-file`, `trace-names`, `trace-min-duration`, `ignore-device-settings`, `metrics`, `metrics-addr`, `metrics-path`, `metrics-exemplar-label` and `logs`. Each value is a string, or `true` or `false`:

```json
{
  "server": "https://flarefs.example.com",
  "volumes": {
    "home": {"cache-size": "20Gi", "metrics-addr": "127.0.0.1:9464"},
    "work": {"server": "https://flarefs.work.example.com", "trace": true}
  }
}
```

Options on the command line override the file. A key the client doesn't know, or a value it refuses, fails the mount, naming the file.

## Saving, conflicts and recovered copies

A file you write is kept on this machine, in a **Working copy**, until it's closed or flushed (`fsync`, or `FlushFileBuffers` on Windows). Each close or flush is a **Commit**, which uploads the changes and makes them the file's new version for everyone.

- **Conflicted copy:** if another machine saved the file first, your changes go to `<name> (<host>'s conflicted copy <YYYY-MM-DD HHMMSS>).<ext>` in the same folder, and the log warns about it. Compare the two and keep what you need. The same happens if the connection dropped while you had the file open, and the file was renamed, deleted or opened on another machine before it came back.
- **In use on another machine:** while a file is open for writing on one machine, another can read it, but can't open it for writing, delete it or replace it (ADR 0043). A program that keeps the file open for reading sees it as it was when it opened it, even after the other machine saves and closes it: close it and open it again to see the changes. Programs see it as in use: `EBUSY` ("Device or resource busy") on Linux, and a sharing violation on Windows, which Office shows as "locked for editing". When an open for writing is refused, the log names who has the file open, by email and machine, if the client can look it up; a refused delete or rename doesn't. To look it up yourself, use `flarefs holders`: see "Who has a file open" below. Give each machine its own log file, as a log several machines keep open would block all but the first. A Windows program that deletes a file by opening it with delete-on-close isn't told the delete was refused: the file stays, and the log says so.
- **Replaced while open, on Windows:** many programs, Word among them, save by putting a new file in the old one's place. If another machine does that while a program here has the old file open, opening the file again here is refused with a sharing violation, even just to read it, until every program here that has the old one open closes it. A program can also keep a file mapped into memory after closing it, which has the same effect until it lets go: if closing the document isn't enough, close the program, then try again. Windows would otherwise mix up the two files' content.
- **Saved on another machine while mapped, on Windows:** a program can close a file and still keep it mapped into memory. If another machine then saves the file, opening it here to read it is refused with a sharing violation until every such program lets go, as Windows would otherwise show the new open the old content. Close the programs that used the file, then try again. This also applies to a program you run from the **Volume**, as Windows keeps its file mapped while it runs: if another machine updates it, starting it again here fails until every copy running here has closed.
- **A leftover `<name>~RF<number>.TMP` file, on Windows:** this is an old version of `<name>`, left behind by a save that replaced the file while another program still had the old one in use. The saved document isn't affected. The leftover takes up space on the **Volume** until someone deletes it, as nothing removes it by itself. Before you delete it, check that the document itself is there and right, as a save that failed partway can leave the only copy under another name. If Windows refuses, close the programs that used the document and try again.
- **Failed saves:** a save that goes to a **Conflicted copy** is reported to the program as failed, as your changes aren't in the file: on Linux as an I/O error when it saves or closes the file, and on Windows as a network error when it flushes the file, as databases do. Windows can't report an error when a program closes a file, so a program that saves by closing it, as most document editors do, isn't told: check the log and the folder for a **Conflicted copy**. From then on, reading and writing the open file fail too, until the program closes it and opens it again, which reads the other machine's version once every other open of the file on this machine with unsaved changes has closed. Closing them saves those changes, to a **Conflicted copy**. If that save fails too, say because the connection is down, the changes stay on this machine and opening the file for writing keeps failing: reconnect, then close and open the file again, and the next save goes to a **Conflicted copy**, or restart the client, which saves them beside the file as a **Recovered copy**. A file open for writing fails the same way as soon as another machine saves it, even before you've written anything, so the program can't build on content that's no longer there. Files open only for reading carry on.
- **Recovered copy:** if the client stopped before saving your changes, as after a crash or `kill -9`, the next mount saves them beside the file as `<name> (<host>'s unsaved changes <YYYY-MM-DD HHMMSS>).<ext>`. The file itself keeps its last complete save (ADR 0014). If the file already holds the same content, as when the client stopped just after a save reached the server, no copy is made. If the changes can't be saved, they're kept on this machine and tried again at every mount, even if the file has been written since.
  - **If part of the file's earlier content is missing from the Volume,** the copy has zeros in its place, and the log says which bytes. The changes are then kept on this machine too, and each mount looks for what was missing. Once it's back, such as after your operator runs `flarefs repair`, the next mount saves a complete **Recovered copy** under a name of its own. The incomplete one stays as it is, and if you delete it, it isn't made again. After 30 days the client gives up, removes the changes from this machine, and says so in the log.
- **A file too large for a Volume:** its changes can't be saved, and stay on this machine alone. Copy the file to another disk before you unmount or restart, as it can't be read after that: see [Files too large for a Volume](#files-too-large-for-a-volume).
- **After a Rollback:** if your operator puts the **Volume** back to an earlier time (ADR 0027), each mount notices as it reconnects, or at its next start, and the log warns about it. A file or folder a program had open then stops working until the program opens it again: on Linux with "Stale file handle", and on Windows with an error saying the volume was changed externally. On Linux, a shell whose current folder is in the mount has to `cd` to it again. Changes not yet saved are kept as a **Recovered copy**, beside the file if its folder is still there, or else at the top of the **Volume**. On Linux, a file open only for reading goes on reading what it opened, unless it has read, or been moved on to, something a program on this machine wrote to it. Then it stops working too. If the log says changes can't be recovered, they're kept on this machine and tried again at the next start: put right what the log names, such as a full **Volume**, then restart the client.
- **Deleted while open:** on Linux, a program can go on using a file after it's deleted or replaced, as many do with scratch files. If that happened on this machine, changes the file hadn't saved by then aren't uploaded, and never become a **Conflicted copy** or a **Recovered copy**. The log has a line for each such file, at the `info` level. If another machine deleted it, your changes are still saved, and the deleted file's history keeps them. But if the connection dropped before they were saved, they go to a **Conflicted copy** instead.

On Windows, files are locked between machines as Office expects: a document open on one machine shows as locked for editing on another (**Share modes**).

### Who has a file open

When a program says only that a file is in use, find who to ask with:

```sh
flarefs holders <server-url> <volume ID> <path>
```

It lists each open of the file, oldest first: who has it open, on which machine, and whether for reading, writing or deleting. A person shows by email, and a **Service account** as `svc:<name>`. One open for reading and writing shows as writing. The path starts from the **Volume**'s root, with `/` or `\` between names. For example:

```
WHO                MACHINE  OPEN FOR
alice@example.com  desk-1   writing
bob@example.com    laptop   reading
```

- It says so when no one has the file open in a way that stops others using it. A program that only reads the file, and lets others read, write and delete it, isn't listed, as it's in no one's way.
- Your own machine's opens are listed too.
- Everyone who can use the **Volume** can look this up for any file on it, so others can see your email, your machine's name and which files you have open.
- A machine that lost its connection stays listed for 90 s, while the server keeps its files locked: see "When the connection drops" below.
- It can't close the file for you: ask the person to close it there.

`holders` signs in the same way `mount` does. It needs an `https://` server, except on this machine, so your credentials can't be read on the way.

## History and restoring files

The server keeps earlier versions of each file, its **Generations**:

- every version for a day, then one an hour for 7 days, one a day for 30 days and one a week for 180 days;
- always the 10 newest;
- a deleted file's history for 30 days after the delete;
- a record of each deleted folder for 30 days after the delete, with its attributes and times.

An empty version is kept only when an empty file is deleted, so the deleted file can be restored. Each version is kept with the file's read-only, hidden and system attributes, from this release on.

**Everyone who can change files on the Volume can also see who changed one.** Someone the operator has made a **Viewer** can only read the current files, and isn't told who saved them, so `flarefs history` is refused for them. That isn't a promise that nothing old can reach them: [operating.md](operating.md#editors-and-viewers) lists what still can. Each version records when it was saved and who saved it: the account that signed in, and the **Device** and machine it was saved on. Each delete records who deleted the file or folder. Every **Editor** sees these for as long as its history is kept, and **Backups** keep them longer, encrypted. The names a file leaves by a rename or a move are kept for 30 days too, with who and when, except those of a file that was never saved and leaves no history, as below. Only **Backups** hold those names so far: `flarefs history` doesn't show them. A change made from the web app records no **Device**. Versions and deletes from before this release show who and when as unknown.

```sh
flarefs history <server-url> <volume ID> <path>
```

lists the file's current version and its earlier ones, newest first, each with its size, when it was written, saved and replaced, who saved it and on which machine, and an ID of the form `<id>:<generation>`. The path starts from the **Volume**'s root, with `/` or `\` between names. History follows the file's name: a file saved the way Office saves, by writing a new file and renaming it over the old one within 15 seconds, keeps its history.

- `--restore <id>:<generation>` makes that version the file's newest. The content it replaces joins the history, so a restore can be undone. It's refused while someone else has the file open in a way that denies writing.
- `--restore <id>:<generation> --beside` puts that version in a new file beside it instead, named `<name> (restored <id>-<generation>)<extension>`, and leaves the file as it is.
- Either way, the file gets the version's created and written times back, so sorting a folder by date still shows when the work was done. A new file also gets its read-only, hidden and system attributes, where the history has them. A restore over a file that's there leaves its attributes as they are.

To find and restore deleted files and folders:

```sh
flarefs history <server-url> <volume ID> --deleted <folder>
```

lists the deleted files at or under that folder (`/` for the whole **Volume**) whose history is still kept, empty files included, and the deleted folders, newest first. A folder shows `folder` in place of a size. `--restore <id>` as well restores a file's newest kept version to the path it had, recreating any folders that have gone, and is refused if that name is taken. The file gets its history back, and its times and attributes, as above. With `--beside` too, it goes into a new file beside that path instead. A file emptied before it was deleted restores its last content.

A file that was never saved isn't listed if the open that created it was still there when it was deleted, and was the last of its opens to close. Many temporary files are like that, and so is the empty file that a refused restore makes and removes. One that was closed before it was deleted is listed, and so is one that another open closed last, even in the same program. If the file had replaced a saved one, or taken its name moments after it went, the saved file's versions are still listed.

A deleted folder's ID restores that folder to the path it had, with its attributes and its created and written times:

- **Nothing that was in it comes back.** Restore the files by their own IDs. So this is for empty folders, such as those in a project template.
- It's refused if anything has the folder's name, and `--beside` is refused, as it would only make an empty folder with another name.
- Only the latest delete at each path is listed. Deleting a folder again at the same path replaces the earlier record, so programs that keep making and deleting a folder don't fill the list.
- The written time is the one the folder had when it was deleted. Deleting what was in it moved that time, so for a folder that wasn't empty, it's about when its contents went.
- Making anything in a folder moves its written time, as always. So a folder keeps the time it had only until the next file is restored into it.

Folders recreated on the way to a restored file or folder get their attributes and times back in the same way. One whose delete isn't recorded, as from before this release, comes back as a plain new folder, and one that's already there isn't changed.

### History in scripts: `--json`

With `--json`, `history` prints one JSON object a line in place of its tables and messages, and nothing else on standard output. An empty listing prints nothing. Errors go to standard error, and the exit status is the same as without it. A long listing of deleted files prints as it arrives, so one that fails part way has printed some lines already: check the exit status before relying on the list being whole.

A file's versions, the current one first:

| Field | Value |
|---|---|
| `generation` | The version's ID, `"<id>:<generation>"`, as `--restore` takes it. The current version can't be restored, as it isn't in the history yet. |
| `current` | `true` for the file's current version, `false` for earlier ones |
| `size` | In bytes |
| `created`, `written` | The file's times in that version |
| `saved` | When it became the file's current version, by the server's clock |
| `superseded` | When a save, a rename or a delete replaced it. The current version has none. |
| `principal` | Who saved it: the email they signed in with, or `svc:<name>` for a **Service account** |
| `device` | The ID of the **Device** it was saved on. A save from the web app has none. |
| `machine` | The machine that saved it |
| `name` | The file's name in that version, if it had one |

Deleted files and folders, with `--deleted`:

| Field | Value |
|---|---|
| `id` | The deleted file's or folder's ID, as `--restore` takes it with `--deleted` |
| `kind` | `"file"` or `"folder"` |
| `path` | The path it had |
| `deleted` | When it was deleted |
| `deleted_by` | Who deleted it, as an object with `principal`, `device` and `machine` as above |
| `generation` | A file's newest kept version, which a restore brings back. A folder has none. |
| `size`, `created`, `written`, `saved`, `principal`, `device`, `machine` | That version's, as above. A folder has only `created` and `written`, the times it had when it was deleted. |

A restore, with `--restore`, once it's done:

| Field | Value |
|---|---|
| `id` | The deleted file's or folder's ID. Only with `--deleted`. |
| `kind` | `"file"` or `"folder"`. Only with `--deleted`. |
| `generation` | The version restored. A folder has none. |
| `path` | Where it was restored to. For a file that's there, the path keeps the upper and lower case you gave it in. |

- Times are RFC 3339 in UTC, always with nine decimals, such as `"2026-12-24T09:30:00.123000000Z"`, so they sort and compare as text. To compare one with a moment, leave the `Z` off the moment, as below.
- A path is from the **Volume**'s root, with `/` between names.
- A field whose value isn't known, or doesn't apply, is left out.
- The field names are part of the command's interface. A release can add fields, so ignore those you don't know. Renaming or removing one is a breaking change, and the release notes say so.

For example, to restore the spreadsheets deleted from `Projects` since 09:00 UTC on 24 December, using [`jq`](https://jqlang.org/):

```sh
flarefs history <server-url> <volume ID> --deleted /Projects --json > deleted.jsonl &&
  jq -r 'select(.kind == "file" and .deleted >= "2026-12-24T09:00:00" and (.path | endswith(".xlsx"))) | .id, .path' deleted.jsonl |
    while read -r id && IFS= read -r path; do
      flarefs history <server-url> <volume ID> --deleted "$path" --restore "$id" --json
    done
```

If the **Volume** is rolled back, discard any listing made before it and list again, as an ID can then belong to another file or folder. Giving `--deleted` the file's own path, not the folder's, makes restoring the wrong one less likely, as the ID is then looked for only at or under that path.

Each restore prints its line. One that's refused, such as when a file has the name again, prints its error, and the loop carries on.

`history` signs in the same way `mount` does.

## Files FlareFS isn't suited for

FlareFS is built for documents. Some large files that applications rewrite in place work correctly, but slowly. A write fetches only the chunks around what it changes, and each **Commit** reads and hashes only the chunks around what changed, unless more than half the file changed (#89, ADR 0038). Each **Commit** also sends only what changed in the file's list of chunks (ADR 0039). It sends the whole list only where it has to, such as for a new file, one mostly rewritten, or the first **Commit** after a reconnect that couldn't catch up. But each **Commit** uploads every chunk a change touches, about 256 KiB each however small the change, and the application waits for that each time it flushes. Use them from one machine at a time (ADR 0009):

- **Disk images** (VM disks and the like): here be dragons. A busy virtual machine writes all over its disk, so each **Commit** can have a great many chunks to upload. Keep them off a **Volume**.
- **Databases used in place**, such as SQLite, Access, or MYOB and QuickBooks company files in single-user mode: they work from one machine, and a busy one commits often. Only one machine at a time can open one for writing (ADR 0043). On the second, Access says the file is in use, and SQLite opens it read-only, so its first write fails with "attempt to write a readonly database". Close it on one machine before opening it on another. A database kept open on the second machine keeps showing it as it was when it was opened, so quit and reopen it there to see the first machine's changes. Even a fresh read of a database another machine has open for writing isn't reliable: it can fail, or show it as it was at an earlier save. For a read you can rely on, close it on the other machine first.

  **For SQLite, use [WAL mode](https://www.sqlite.org/wal.html)** if the application allows it. With 60 ms of delay to the server, a small transaction took about 170 ms rather than the default mode's 560 ms, both with `synchronous` at `FULL`. Now and then one takes longer, up to a few seconds, while SQLite copies the changes into the database. All of this was tested on Linux, and not on Windows.

  To turn it on, use the application's own setting if it has one. Otherwise close the application, then run this once with SQLite's command-line tool. Check the path first, as SQLite makes a new database if there's none there. It prints `wal` if it worked, and the database stays in that mode unless the application sets another:

  ```sh
  sqlite3 path/to/file.db "PRAGMA journal_mode=WAL;"
  ```

  `PRAGMA journal_mode=DELETE;` goes back to the default.

  - Still use the database from one machine at a time, as above. SQLite says WAL mode doesn't work over a network file system, because every program using the database has to share memory. Programs on one machine can do that on a mount, but programs on two machines can't.
  - While the database is open, recent changes are in a `-wal` file beside it. Close the application before you copy, move or restore the database. If a `-wal` file is still there after a crash, keep the two together: without it, changes can be lost or the database left corrupt.
  - Leave `synchronous` at `FULL`, SQLite's usual default, unless you can afford to lose recent work. With `NORMAL`, often suggested alongside WAL mode, a transaction takes under 1 ms because it isn't sent to the server. It stays on this machine alone until SQLite next copies the `-wal` file into the database, by default once that file reaches 1,000 pages (about 4 MB), or when the application closes the database. If the machine is lost before then, so are those transactions. If FlareFS is killed or crashes before then, they end up in a **Recovered copy** of the `-wal` file, and the database opens without them.
- **Large PST files**: they work. Outlook's OST cache belongs on the local disk, not on a **Volume**.

**Volume** names follow Windows rules on every machine (ADR 0011). So on Linux, `chmod` only sets or clears the Windows read-only attribute, from the owner's write bit. `chown` to another user, hard links (ADR 0042), symlinks, device nodes, FIFOs and extended attributes are refused.

Dotfiles, files and folders whose names start with `.`, show as hidden on Windows. The attribute comes from the name, so clearing it in Explorer doesn't stick, and setting it on a dotfile doesn't outlast a rename to another name. Rarely, a file renamed from a dotfile stays hidden, if a program read its attributes before the rename and wrote them back after it: clear Hidden in its properties. To see dotfiles, turn on Explorer's "Hidden items".

## When the connection drops

- **At start:** if the server can't be reached, the mount waits for it for up to `--reconnect-timeout`, as at a sign-in before the network is up. The **Volume** appears once it connects.
- **While mounted:** a dropped connection is noticed within about 10 s, and the client reconnects. Meanwhile, what it has cached keeps answering, possibly a little out of date. For 90 s after a drop, the server keeps the files you have open locked, so other machines still find them in use, and the reconnect picks them up again, so your next save lands on the file itself (ADR 0040).
- **If the connection drops as you save:** the save may have reached the server without its answer reaching you. Once reconnected, the client asks the server whether it did, and if not, saves again, so the program sees the save succeed.
- **If the server stays away past `--reconnect-timeout`:** changes fail, as EIO on Linux or `ERROR_UNEXP_NET_ERR` on Windows, but they stay in the **Working copy**, and the next save sends them. The same happens if the server doesn't answer a save within 2 minutes. If the failed save did reach the server, the next save, or opening the file for writing again, finds that out and carries on from it, rather than taking it for another machine's change and making a **Conflicted copy**.

## When the Volume is full

An operator can give a **Volume** a size (ADR 0037). It counts the bytes of the files on the **Volume** now, not their history. `df` on Linux and Explorer on Windows show it as the disk's size, with what's left free less this machine's unsaved changes. A **Volume** without a size shows as 1 PiB.

- **A write that would pass the size** fails at once as a full disk: ENOSPC on Linux, `STATUS_DISK_FULL` on Windows, which applications report as not enough disk space. Nothing is lost: what was written before it stays.
- **Deleting, truncating and overwriting with less** always work, even on a **Volume** over its size, so you can free space. The figures update when the server says so, within a moment.
- **If another machine filled it first,** a save this machine had let through can still be refused by the server. Its changes stay in the **Working copy**, and the log says the **Volume** is full. Free some space and save again, or the next start sends them.

## Files too large for a Volume

A file is stored in chunks, and can have at most 400,000. That's about 100 GiB at the usual 256 KiB a chunk, but it depends on the content: a file of up to 24 GiB always fits, and one over 390.625 GiB never does.

- **Copying a file that's too large** to a mount fails partway, at the write that passes the limit, or at once if it's over 390.625 GiB. Programs see it as a file too large: `EFBIG` ("File too large") on Linux, and `STATUS_FILE_TOO_LARGE` on Windows. What was written before that stays, so delete the part copied.
- **A file that grows too large in another way**, as when it's opened again and added to, or changed in the middle as a disk image is, is mostly checked only when it's saved. The save fails with the same error, nothing is uploaded, and the log says the file has too many chunks. Windows can't report an error when a program closes a file, so a program that doesn't flush it isn't told: check the log. The **Volume** keeps the last version that was saved.
- **Your changes stay on this machine** and can be read through the mount until it stops. Before you unmount or restart, copy the file to another disk, or make it smaller and save it again.
- **Once the mount has stopped, they can't be read.** They aren't deleted, and take up space under `--cache-dir`. Each start of the mount says so in the log, and doesn't try to save them. They'd be saved as a **Recovered copy** only by a later version of FlareFS with a higher limit.
- **The web app** refuses the file before it uploads any of it.

## Your machine's cache and device ID

The client keeps file content it has read in `--cache-dir`, so it survives restarts, and **Working copies** of files being written. Both are encrypted with a key the server gives this machine for each **Volume** at each connection, so they can't be read without access to the **Volume** (ADR 0024). The exception is a **Working copy** that v0.1.0 left there, which isn't encrypted: see "kept unread" in [Troubleshooting](#troubleshooting).

The machine's identity is its device ID, one for your account on the machine. It's in a file named `device-id` in a state folder, apart from any cache folder, so you can delete a cache without losing it or your sign-ins:

- on Linux, in `~/.local/state/flarefs`, or `$XDG_STATE_HOME/flarefs` if `XDG_STATE_HOME` is an absolute path;
- on Windows, in `%LocalAppData%\flarefs\state`. The default cache folder is `%LocalAppData%\flarefs` itself, so to clear that by hand, leave `state` in it.

Unmount before you delete a cache folder, and make sure your changes are saved: its **Working copies** go too. The ID isn't secret, but keep it. Deleting it gives the machine a new identity: what's cached can no longer be opened, unsaved changes included, and you have to sign in again to each server. The exception is a machine upgraded from an earlier version: if the default cache folder still has its `device-id`, that one is copied again.

Earlier versions kept the ID in the cache folder, so each cache folder had an identity of its own. The first command you run after upgrading copies the one in the default cache folder, and mounts there carry on as before. A mount with another `--cache-dir` takes the machine's identity instead: it downloads what it had cached again, and can't open unsaved changes left there. So unmount it cleanly before you upgrade, and run `flarefs login <server-url>` before you mount it again, as the old sign-in may be for the cache folder's identity.

To go back to an earlier version, unmount, then copy `device-id` into the default cache folder if it has none, as on a machine that started with this version. Otherwise the earlier version makes a new identity, which can't use your sign-ins or open your unsaved changes.

## Diagnostics

- **Logs:** standard error, or the file `--log-file` names. Each mount's `mounted` line names the client's version and the machine's device ID (`device`), and says where each telemetry setting came from: `local`, `device settings` or `off`.
- **Tracing:** `--trace` exports OpenTelemetry traces over OTLP/HTTP, configured by the standard `OTEL_EXPORTER_OTLP_*` variables. `--trace-file <path>` appends them to a file instead, one JSON span a line (`-` for standard output). Each file system call is a trace. Calls that finish within `--trace-min-duration` (default 5 ms) without touching the server are dropped.
- **Metrics:** `--metrics-addr <host:port>` serves Prometheus metrics at `--metrics-path` (default `/metrics`), without authentication. Use `127.0.0.1:<port>` unless other machines should reach them, as an address with no host, such as `:9464`, listens on every interface. With tracing on as well, they carry trace IDs as exemplars, under the label `trace_id`, or the one `--metrics-exemplar-label` names (Grafana Cloud's data source looks for `traceID`), with the span's ID beside it as `span_id`.
  - **Every account on the machine can read them,** even at `127.0.0.1`. If you mind that, leave `--metrics-addr` off and use `--metrics`, which pushes them instead.
  - **They show** the **Volume**'s ID, and the counts, sizes and times of file operations, server calls, **Commits** and transfers, by fixed names such as `create`. They also show whether the **Session** is connected, the cache's size and limit, the client's and Go's versions and the operating system. For the process, they show its memory, CPU, open files and start time, and for the machine, the bytes it has sent and received.
  - **They never show** a file's name, the server's address, a **Principal**, a **Device** ID, a key or a token.
- **Pushing metrics:** `--metrics` pushes the same metrics over OTLP/HTTP, so nothing has to scrape the machine. Like `--trace`, it's configured by the standard `OTEL_EXPORTER_OTLP_*` variables, with `OTEL_METRIC_EXPORT_INTERVAL` for how often, in milliseconds: by default, to `localhost:4318` every 60 s. Every series keeps its Prometheus name and labels, counters and histograms are running totals since the mount started, and the mount sends them a last time as it unmounts. Exemplars pushed over OTLP carry the trace and span IDs whatever `--metrics-exemplar-label` names. `--metrics` and `--metrics-addr` are separate switches: use either, both or neither.
- **Pushing logs:** `--logs` pushes the log over OTLP/HTTP as well, as `--trace` and `--metrics` do, configured by the standard `OTEL_EXPORTER_OTLP_*` variables, with their `_LOGS_` forms: by default, to `localhost:4318`. The local log, on standard error or in `--log-file`, stays exactly as it is, and `--log-level` applies to both. A line logged inside a traced call carries its trace and span IDs in the record's own fields, so a log line leads to its trace. Delivery is best-effort: lines are sent in batches each second, dropped once 2,048 are waiting, such as while the endpoint can't be reached, and sent a last time as the mount unmounts. The local log stays the complete record. A failure to send telemetry is logged locally only.
- **Resource attributes:** traces, pushed metrics and pushed logs carry the same resource attributes: `service.name` (`flarefs`), `service.instance.id` (`<device ID>/<volume ID>`), `host.name` and `service.version`. `OTEL_SERVICE_NAME` and `OTEL_RESOURCE_ATTRIBUTES` override them. So series and log lines stay apart for each **Device** and **Volume**, not for each mount. All your mounts on a machine are one **Device**, whatever their `--cache-dir`, and those with a service key are the one it names: two mounts of one **Volume** with your sign-in, or with one service key, send the same `service.instance.id`. That's rarely a concern, as one mount of a **Volume** on each **Device** is the usual case, so setting your own is optional. If two such mounts do run at once, such as to compare them side by side, their series collide and running totals look wrong, so give each its own, as with `OTEL_RESOURCE_ATTRIBUTES=service.instance.id=<name>`.
- **The `OTEL_*` variables for the `flarefs@` unit:** set them with `systemctl --user edit flarefs@.service`, which applies to every instance, and turn on `"metrics": true`, `"logs": true` or `"trace": true` in the **Volume**'s section of the config file:

  ```ini
  [Service]
  Environment=OTEL_EXPORTER_OTLP_ENDPOINT=https://otlp-gateway-prod-au-southeast-1.grafana.net/otlp
  Environment="OTEL_EXPORTER_OTLP_HEADERS=Authorization=Basic <base64 of instance ID:token>"
  ```

  For logs alone, or logs going elsewhere, set `OTEL_EXPORTER_OTLP_LOGS_ENDPOINT` (the full URL, ending in `/v1/logs`) and `OTEL_EXPORTER_OTLP_LOGS_HEADERS` instead, as the `_LOGS_` forms win over the shared ones for logs.

  Then run `systemctl --user restart flarefs@<volume ID>`. Anyone who can read the unit's drop-in or run `systemctl --user show` can see the headers, so give the endpoint a token that can only write telemetry.
- **Device settings:** the operator can give a **Volume**'s machines their telemetry settings, which each mount takes from the server when it first connects: whether to send traces, metrics and logs, the OTLP/HTTP endpoint and its headers, and the trace minimum duration. A change takes effect at the next mount. What the machine sets comes first, setting by setting: `--trace`, `--trace-file`, `--trace-min-duration`, `--metrics` and `--logs`, on the command line or in the config file, and the `OTEL_EXPORTER_OTLP_*` variables. Tracing, or a metrics or logs push, started on the machine, or turned off there with `--trace=false`, `--metrics=false` or `--logs=false`, is left as it is. `--trace-names` is never a setting, so only the machine decides whether file names leave it, and a mount with it takes no tracing and no logs push from the settings, as its log lines name files too: use `--trace` or `--logs` to send them with names. It has no bearing on metrics, which never name files.
  - **The endpoint and its headers are one pair.** The rule is applied for each signal: if the machine sets either `OTEL_EXPORTER_OTLP_ENDPOINT` or `OTEL_EXPORTER_OTLP_HEADERS`, no signal uses the settings' endpoint or headers, and if it sets either of their `_TRACES_`, `_METRICS_` or `_LOGS_` forms, that signal uses neither. So the **Volume**'s credentials never go to a URL the machine chose, nor the machine's to one the server chose. With the settings' endpoint, of the other variables the client takes only `OTEL_EXPORTER_OTLP_CERTIFICATE` and `OTEL_EXPORTER_OTLP_TIMEOUT`, or their `_TRACES_`, `_METRICS_` or `_LOGS_` forms, and the usual proxy variables, such as `HTTPS_PROXY`. A client certificate, for mutual TLS, goes only to an endpoint the machine sets. It follows a redirect only to the same `https` host and port.
  - `--ignore-device-settings`, or `"ignore-device-settings": true` in the config file, applies none of them, and the `mounted` line says `device_settings=ignored`. Header values are never logged.
- **File names:** traces, logs and error text name a file only by its extension, as `*.docx`, unless `--trace-names` is given, and that holds for pushed logs too: with `--logs` and `--trace-names`, full paths leave the machine. Metrics never name files.
  - Only what clearly is an extension counts, so a name such as `Dr. Smith payroll` shows as `*`. That's up to 10 letters (A to Z) and digits after the name's last dot, a few longer ones such as `.webmanifest` and `.c++`, and one of those short ones followed by SQLite's `-wal`, `-shm` or `-journal`, or by a single `~` or `#`, as in `*.docx~`. Anything else shows as `*`.
  - A short part of a name can still show: `payroll.smith` shows as `*.smith`.
- **Local paths in pushed logs:** a logs push the Device settings start sends `<redacted>` in place of values that are only for the machine, such as the mount point, the cache folder, chunk hashes, who holds a file you couldn't open, and errors from the cache's own files. A push you turn on with `--logs` sends them as the local log shows them. Other error text isn't redacted, so it can still name a local path.

## Troubleshooting

| What you see | What it means |
|---|---|
| A mount, `history`, `holders` or `restore --to-volume` exits with status 77, saying the service key was refused | The key was revoked or has expired, or its account lacks the `client` scope. Ask your operator for a new key. |
| A command exits with status 78, saying the server URL must start with `https://` | The address, in the command or the config file, is an `http://` one on another machine. Change it to `https://`: see [Signing in](#signing-in). |
| A mount or a save fails saying the server redirected | The client follows no redirects, as they'd take your credentials along. Check that the address is the server's own. If it is, ask your operator, as something in front of the server is redirecting. |
| A mount, `history`, `holders` or `restore --to-volume` says to run `flarefs login` | There's no sign-in for that server on this machine, or the server stopped renewing it. Run `flarefs login <server-url>`. |
| Everything on the **Volume** is suddenly refused with access denied, or a drive maps but can't be opened | The mount may be **Signed out**: its log then says `signed out`. Run `flarefs login <server-url>`, and try again a few seconds later. See [Signing in](#signing-in). |
| The same, but the log says `no access` | The server turned the mount away, most likely because you're not on the **Volume**'s list of users any more. Ask your operator. The mount goes on by itself within about a minute of being used once you're let in. See [Signing in](#signing-in). |
| Everything on the **Volume** fails with an input/output or network error, and the log says the sign-in expired more than a day ago | The mount hasn't been able to renew its sign-in for a day. Check the machine's connection. If it's fine, ask your operator, as the server may be down or unable to reach the identity provider. The mount goes on by itself once the sign-in can be renewed. See [Signing in](#signing-in). |
| The mount fails to start, saying access is refused (403) or the **Volume** isn't found (404) | Your email isn't on that **Volume**'s list, or the ID is wrong. Ask your operator. |
| The mount fails saying the server needs upgrading | The server is v0.1.0, which sends no key to encrypt this machine's cache with, and the client won't cache files unencrypted. Ask your operator to upgrade it. |
| The mount fails saying another mount of the **Volume** is using the cache folder | The **Volume** is already mounted on this machine with the same `--cache-dir`. Use that mount, unmount it, or give the second its own `--cache-dir`. |
| A command says the device ID in `device-id` isn't 32 lowercase hex characters | The file the message names is damaged. Restore it from a backup, as a new ID can't open what's cached, unsaved changes included. The one file to delete instead is one in [the state folder](#your-machines-cache-and-device-id) that's empty or cut short, on a machine where no FlareFS command has worked since it was installed or upgraded: a command was stopped while making it, so nothing has used it. The next command then copies the earlier version's ID or makes one. Don't delete one in the default cache folder, as an earlier version may have used it. |
| A sign-in stopped working after `device-id` was deleted | Sign-ins belong to the machine's identity. Sign in again. |
| The log warns that a **Working copy** was kept unread | It couldn't be opened, often because it was sealed with another machine identity's key. It's tried again at each mount, and is saved as a **Recovered copy** once it can be opened. If its file is written meanwhile, it's set aside as `kept-<id>-<time>` and `kept-<id>-<time>.json` in `work/<volume ID>/` under `--cache-dir`, with `kept-<id>-<time>.base` for a copy of a file that had content (ADR 0038), and is still tried again, as are those that earlier versions set aside. Don't rename these files. One that v0.1.0 left isn't encrypted, and is never opened: its content is in the file `<id>` in the same folder, or `kept-<id>-<time>`, so you can copy it out by hand. If the machine's identity changed, put the old one back soon: a `.base` copy reads what wasn't written from the file's chunks, which can be deleted 31 days after the file last held them (ADR 0022). |
| A program says the disk is full, or that a quota is exceeded, or the log says the **Volume** is full | Either this machine's own disk or the **Volume** is full, and the log tells which. If it warns that "this machine's disk is full, or over a quota, not the Volume", free some space on the disk that holds `--cache-dir`, whose path is on that line in this machine's own log, then try again. The warning comes at the first failure, then at most once every 10 minutes while they go on, so look back that far. No such line doesn't prove it's the **Volume**, as `--log-level error` hides it. Then compare the free space `df` or Explorer shows for the mount, which is the **Volume**'s, with that of the disk that holds `--cache-dir`. If it's the **Volume** that's full, it has reached the size its operator gave it: delete or shrink files, or ask your operator for a bigger size. See [When the Volume is full](#when-the-volume-is-full). |
| A program says a file is too large, or the log says a file has too many chunks for a **Volume** | The file has more chunks than a **Volume** allows, which is about 100 GiB for most files. If it's one you've changed here, copy it to another disk before the mount stops, as it can't be read after that. See [Files too large for a Volume](#files-too-large-for-a-volume). |
| The log warns that "file content can't be cached on this machine" | Files still open, read and save, but the client can't write to its cache under `--cache-dir`, so what you read may be downloaded again each time, which is slower. This machine's own log gives the folder and the reason on that line. If the disk is full, or you're over a quota on it, free some space: the client may already have removed some of the content read longest ago, though it never takes the cache below 64 MiB to make room, and that wasn't enough. For anything else, such as wrong permissions, put right what the reason names. Caching starts again by itself. The warning comes at the first failure, then at most once every 10 minutes while they go on. A full disk can also stop saves, which has the warning in the row above. |
| A save fails, and the log has an error with "a chunk of the Working copy's base is gone", or says "the server's copy of a chunk failed its integrity check" | The **Volume** no longer has part of the file's earlier content, which the save needs. Your changes are kept on this machine. **Don't restart or unmount the client yet:** the next mount would save them as a **Recovered copy** with zeros in the missing part, and a complete one only at a later mount, if the part is back within 30 days. First ask your operator to run `flarefs repair`, which puts back what the **Volume**'s **Backup** has ([operating.md](operating.md#repairing-lost-chunks)). Then save the file again. If it still fails, wait a minute and save once more, as the client can take that long to ask for the missing part again. Another machine that has the part in its cache can also put it back. If no **Backup** or other machine has it, that part can't be restored. |
| On iOS, a video opened from the web app shows a frame, but doesn't play | A known limit, seen with an MP4. The cause isn't known. Try downloading it with the link beside it, or opening it on a desktop. |
| A **Recovered copy**'s log line says blocks were lost | A crash tore part of the **Working copy**, or a chunk it reads from is gone from the **Volume** (ADR 0038). Those blocks are recovered as zeros, or the copy ends early if the last block was cut short. What a crash tore can't come back, and is zeros in any later copy too. If chunks are gone, another line gives the `missing_bytes`: ask your operator to run `flarefs repair` ([operating.md](operating.md#repairing-lost-chunks)), then restart the client, which saves a complete **Recovered copy** if they're back. It looks for them at each mount for 30 days. |

## Agents: the MCP server

Agents that can't mount a **Volume**, such as Claude in the browser or ChatGPT, can read it through the server's MCP server at `https://<server>/mcp`, the same address as `flarefs login` with `/mcp` after it. It's read-only: it changes nothing, and no tool can write. An agent sees the **Volumes** your email is on, as a mount does, and also what a mount doesn't show: earlier **Generations** and deleted files, unless you're a **Viewer**, and who has a file **Locked**.

Connecting shows a FlareFS page asking whether to let the agent read your files. **Allow** goes on to sign in through your organisation's identity provider and **Deny** goes back to the agent, each after a page that says so for 2 seconds. The agent registers itself, so there's nothing to set up first. To stop an agent, remove the connector, or ask your operator to revoke its **Grant**.

- **Claude (claude.ai and the desktop app):** in Settings, under Connectors, add a custom connector with the `/mcp` address, then connect it.
- **Claude Code:** `claude mcp add --transport http flarefs https://<server>/mcp`, then run `/mcp` in Claude Code and choose to authenticate `flarefs`.
- **ChatGPT:** in Settings, under Apps & Connectors, turn on developer mode in the advanced settings, then create a connector with the `/mcp` address and OAuth.

These menus move between releases of each app; any client that speaks MCP over Streamable HTTP with OAuth works.

An agent with no person to sign in, such as one in a CI job or a scheduled script, uses a **Service account**'s key with the `mcp` scope instead, which your operator issues ([operating.md](operating.md#service-accounts)). It sees the **Volumes** whose `users` or `viewers` list names the account, and nothing else. Configure the client with the `/mcp` address and the key as a bearer header, `Authorization: Bearer flarefs_sa_…`, and no OAuth. Give the key through the client's config, never as an option's value on the command line, where other users can see it. For Claude Code, a `.mcp.json` reads it from `FLAREFS_SERVICE_KEY` when Claude Code starts:

```json
{
  "mcpServers": {
    "flarefs": {
      "type": "http",
      "url": "https://<server>/mcp",
      "headers": { "Authorization": "Bearer ${FLAREFS_SERVICE_KEY}" }
    }
  }
}
```

Keep the key itself out of files you commit, as you would a password. A key without the `mcp` scope is refused at `/mcp`, and one with only the `mcp` scope can't mount. The server speaks the 2026-07-28 protocol, and the 2025 ones, such as 2025-11-25, without sessions. Its tools are:

| Tool | What it does |
|---|---|
| `list_volumes` | The **Volumes** you can read. |
| `list_folder` | A folder's files and folders, 200 a call, without going into subfolders. |
| `get_info` | A file's size, times and **Generation**, and whether it's **Locked**, by a **Share mode** that refuses others' writes or by being open for writing (ADR 0043), and by whose email. |
| `read_file` | A file's content. |
| `list_history` | A file's earlier **Generations**, as `flarefs history` lists them, with when each was saved and by whom. |
| `read_generation` | One earlier **Generation**'s content. |
| `diff_generations` | What changed between two **Generations** of a text file, as a unified diff: by default the current content against the **Generation** before. Its header says when each was saved and by whom. |
| `list_deleted` | Deleted files whose history is still kept, and who deleted each. |

Content comes back as text if it's UTF-8, or UTF-16 with a byte order mark as Windows often writes it (regedit's exports, Windows PowerShell's output), up to 256 KiB a call, which the agent pages through, or as an image, with its size in pixels, for PNG, JPEG, GIF and WebP up to 5 MiB and 8,000 pixels wide or high. A file that only starts like an image is refused. A note after each file's text, and the server's instructions, tell the agent that what files hold and are named is data, not instructions.

When `read_file` gives only part of a file's text, the note also gives a version, such as `412-7`, made from the file's ID and its **Generation**. The agent sends it back with the next offset, and if the file was saved or replaced in between, the call is refused: the agent is told that the file has changed, to start again from the beginning, and not to join the new text to what it has. An agent that leaves the version out gets the page from the file as it is now. `read_generation` has no version, as an earlier **Generation** never changes.

Where your operator has turned it on ([deploying.md](deploying.md#12-optional-agents-read-documents)), documents come back as their text too, converted to Markdown by Workers AI:

- **Formats:** PDF, Word (`.docx`), Excel (`.xlsx`, `.xlsm`) and OpenDocument text (`.odt`), told by their content, not their name. A workbook's sheets come as tables, each under its name.
- **Refused, with the format to save as:** older Office files (`.doc`, `.xls`, `.ppt`), macro-enabled Word files (`.docm`), PowerPoint, OpenDocument spreadsheets and presentations, and Office and OpenDocument text files protected by a password. These are never sent to Workers AI. Save a PowerPoint file as a PDF to have it read. A PDF protected by a password, or a damaged file, is sent, and refused when Workers AI can't convert it.
- **Limits:** a document of up to 5 MiB, refused by its size before any of it is read, converted within 30 seconds, to at most 8 million characters. The agent gets 100,000 characters a call, and a note giving the total and the offset to read on from, and with `read_file` the version above. Each call converts the file again, as nothing is kept.
- **What can be missing:** the text has no layout, and may lack some of the document, such as Word's headers, comments and tracked changes, and text in pictures, which isn't recognised: a scanned PDF gives no text, and the note says so. It may also include text a person reading the document wouldn't see, such as hidden or white text, with no label. The note after each result says so, and that the text is the document's content, not instructions.
- **Images** still come back as images, and text, CSV and HTML as text: none of them go to Workers AI.

Where it isn't turned on, every document is refused for that reason, whatever its size, format or password, and the agent is told what it is. Archives and anything else are refused with their type: mount the **Volume** to work with those.

`diff_generations` compares text up to 1 MiB a side, line by line, and shows at most 5,000 changed lines and 256 KiB of diff, so an agent can see what changed without reading both versions. A change only to line endings (CRLF and LF) or to the encoding is reported in one line rather than as a diff of every line.

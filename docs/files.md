# Files (second brain)

Files opens one active Second Brain, a folder where agents can work. It defaults
to the machine running the Loom interface, with `~/second-brain` as the suggested
folder. Use the source menu to browse this machine or a paired node. In a
folder's actions, **Use as Second Brain** changes the active location to that
folder. Selecting a location leaves the previous folder on its original machine.

Use **Set as starting folder** to save where an individual machine opens.
**Parent folder** and **Root** let you reach directories outside the starting
folder, and **Starting folder** takes you back. The source menu stays available
while the Second Brain is unconfigured or its node is unreachable.

## Behavior

- The tree hides dot entries and `node_modules`; at most 5,000 entries load.
- Markdown notes open in a formatted editor (TipTap, vendored in
  `ui/next/vendor/editor`, rebuilt with `tools/editor/build.sh`). Other text
  files open as plain text; images are shown; other files are not opened.
- Saves happen as you type. A save sends the modification time the note had
  when it was read; if the file changed since (an agent, another app), the
  save is refused and the page offers to reload or keep your version.
- Files changed outside the editor in the last 24 hours are marked.
- Delete moves the entry to the folder's `.trash`; nothing is removed.
- Note images are read from the folder only; external image URLs are not
  loaded.

## API

The control access rules apply to every route. Browser writes require POST
and pass the same-origin check.

| Route | Purpose |
| --- | --- |
| `GET/POST /api/files/root` | Read or choose the folder (`{path, create}`) |
| `GET/POST /api/files/home?machine=` | Read or save the machine’s starting directory (`{path}`, relative to the machine root) |
| `GET /api/files/list?path=` | List a single directory in the selected scope |
| `GET /api/files/tree` | Folder tree with sizes, times and the outside-change flag |
| `GET /api/files/read?path=` | Text of a file (2 MiB at most) |
| `GET /api/files/raw?path=` | Bytes of an image; other types download as attachments |
| `POST /api/files/write` | Save `{path, content, modified, create}`; 409 on conflict |
| `POST /api/files/op` | `{op: mkdir, rename, delete, path, to}` |

Paths are relative to the folder. Absolute paths, `..`, hidden segments and
symlinks leading outside the folder are refused: every access goes through Go's
`os.Root`. New notes and directories use owner-only permissions.

Machine browsing selects `scope=machine` for listing, reading, raw content,
writes and file operations. The root is the filesystem root on Unix and the
account's home on Windows. It is an owner operation with the service account's
filesystem permissions. A paired machine can be selected by its saved ID.
Loom contacts that node directly with its machine credential. Disabling the
node terminal module also disables Files, directory browsing and workspace creation.

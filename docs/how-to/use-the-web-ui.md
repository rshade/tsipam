# Look at a registry in a browser

Use this to browse one registry without composing list commands: its tenants and
spaces, reservations, pool usage, and history. `tsipam ui` serves the pages from
your own machine and ends when you end it. The pages are read-only. Change the
registry with the [`tsipam` commands](../../README.md).

## Start it

```bash
tsipam ui
```

It prints one line with the address to open:

```text
serving the registry at http://tsipam-<name>.localhost:41234/?key=<secret>; press Ctrl-C to stop
```

Open that address in a browser on the same machine. The host name, port, and
secret are new on every run. The browser resolves a name under `localhost` to
this machine itself: Chrome, Edge, and Firefox did in testing, and Safari is
untested. A script that asks the system resolver may not know the name. Under
WSL, a Windows browser can open the address too, within the limit below; Windows
may take a couple of seconds after the start to reach the new port.

Select the registry as the other registry commands do:

```bash
tsipam ui --registry-dir /etc/tsipam --tailnet production
tsipam ui --registry sqlite://./tsipam.db
```

The registry must exist already. `ui` shows that one tailnet and creates nothing.
Like the list commands, it upgrades a SQLite database written by an older
`tsipam` when it reads it, with `--dry-run` too.

Press Ctrl-C to stop. Terminating the process or closing its terminal also ends
it. Under `nohup` it outlives the terminal, and terminating it still ends it.

## What the pages show

Pages read the registry only. They never call the Tailscale API or a cloud
provider, so `ui` needs no credentials.

Because nothing compares the registry with the live tailnet here, the drift page
says that no comparison runs, and the pool page says that free blocks are
unknown. Run `tsipam plan` for a comparison. History needs a
[SQLite registry](run-a-sqlite-registry.md).

To hide identities, start it sanitized:

```bash
tsipam ui --sanitize identity
```

The pages then show placeholders for names, addresses, and owners, and searching
for a real name finds nothing. Descriptions and tickets stay as written, as in
the commands' output, so read them before you share a page. The printed address
is not replaced.

## Keep the address to yourself

The address holds the run's secret. Whoever has it, and can reach the port, can
read everything you can read in that registry. Opening it stores the secret in a
browser cookie and removes it from the address bar. It is not written to logs or
traces, but a terminal scrollback or a captured job log keeps it until you clear
it. It stops working when the run ends.

If the browser shows "Open the address that tsipam ui printed", paste the whole
printed address into the address bar. Some browsers hold back the cookie when the
address is opened from a link on another site.

## Limits

- It listens on `127.0.0.1` and `::1`, on one port, and nowhere else. `--listen`
  takes either address with a port, such as `--listen 127.0.0.1:8080`, to fix
  the port. It does not start when another program holds that port on either
  address.
- It speaks plain HTTP, which stays on the machine.
- It answers only requests addressed to the run's host name. It refuses
  `127.0.0.1` and `localhost`.
- To forward it over SSH, keep the same port number on both ends, and forward
  both of your computer's loopback addresses so that no other program there can
  answer on one:

  ```bash
  ssh -o ExitOnForwardFailure=yes -L 127.0.0.1:8080:127.0.0.1:8080 \
    -L '[::1]:8080:127.0.0.1:8080' <host>
  ```

- Under WSL, `ui` holds the port inside Linux only. Windows forwards it when the
  port is free on the Windows side, but a Windows program that already holds it
  answers your Windows browser instead, and receives the address with its secret.
  Do not fix the port with `--listen` under WSL, or run the Windows build of
  `tsipam`, which holds the port on Windows.
- A browser keeps cookies by host name, not by port. The run's own name keeps its
  cookie away from other programs on this machine for as long as they do not learn
  the name, which is in the printed address and in your browser's history. A
  program that runs as you can usually read the registry anyway.
- There are no user accounts: the run has your authority and no other.

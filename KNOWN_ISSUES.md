# Known issues

What was checked on hardware, what is assumed, what the conformance suite
leaves alone and what only a switch can answer, in short; the sections
after it hold the details. A page is one of the 08.0.30 command reference
unless a guide is named. An item a switch can confirm or refute ends in
`<!-- conformance: NAME -->`, by which the checks of `icx-conformance`
claim it; a test fails for a marked item no check claims, and for an item
of "Not verified on a switch" without a marker.

## Release limits

What a user meets first; each is told in full below.

- One switch was checked: an ICX6430-C12 with the switch image of
  08.0.30u. The lines of the router image, and every other model, are
  taken from the manuals and from captures.
- A configuration line the grammar has no command for is not in the tree:
  a client does not see it, and a Set that removes its block removes it.
- Restarting a switch, replacing its software, boot code or PoE firmware
  (gNOI System and OS) and the save a Set asks for ran against `sim` only.
- gNMI, gNOI and gNSI are always served; `-gnoi` and `-gnsi` are removed.
  `-settings` and `-secrets` are required; a missing `gateway.json` starts
  the gateway with no switches.
- A role covers the whole tree, and every switch unless the caller's line
  of the credentials names some (`targets=`). Secrets read as their mask,
  whatever the role.
- No version of the library is tagged; its API may change.
- `known-hosts`, `record` and `config` name files on the gateway's host,
  not keys of `-settings`: in Kubernetes they are mounted.
- Certz writes `certz.json` in gnxi-kit's profile format. A file from an
  earlier development build is not a profile store.
- gNMI uses the kit's diagnostic text for path, model and snapshot errors.
  Clients should use the gRPC status code rather than match the full message.

## State

### Verified on a switch

- One switch: an ICX6430-C12, one unit, switch image ICX64S08030u, version
  08.0.30uT311, in use (its ports and management VLAN carry traffic), with
  three test ports without a link. What it showed is said below as "seen
  on the ICX6430".
- `icx-conformance`, its runs merged: 1152 checks held, the differences
  of earlier runs all folded into the grammar, 1949 not run: 1436 of those are lines of
  the router image, about 450 excluded (below), about 100 change the
  starting configuration and run only where named. The runs went in
  stages: the dry run, the guard check, the named checks, the test ports'
  lines, new VLANs, every node with `-new-only` (its seventh pass without a
  difference), then the units that change and restore `logging console`,
  `clock summer-time`, `ip dns server-address`, the host name, the users and
  SNMP users (`-risky`), and the `ntp` block up to `disable serve`, where
  the run stopped and the model was wrong (now `Keeps`), then those of
  `jumbo`, `ip multicast`, `telnet server`, `web-management` and
  `snmp-server enable vlan`, which differed in six places, since folded
  into the grammar and run again without a difference.
- The gateway against the same switch: 50 Sets of one port's name in a
  row, 0.99 s each in the gateway (median; 1.04 s at the client) with 12
  commands and one session throughout; a change by another session kept
  and sent to subscribers; a refused line taken back (`Aborted`) and the
  guard cancelled; a gateway killed after `reload after 00:00:30` left a
  reload 30 minutes ahead, which the restarted gateway reported
  (`scheduled`) and refused Sets for until it was cancelled by hand. Each
  of these left the running and saved configuration and `show reload` as
  they were, byte for byte.
- The serial console of the same ICX6430, through a PL2303 adapter at
  9600 8N1, in its first runs, all on one day: `icx-conformance -serial`
  as a dry run, the named checks of the console (15 held) and the node
  checks of the test ports (255 held, 1 differed:
  `node/interface/ethernet/disable`, where a notice of the PoE controller
  came between a typed line and its echo; see "Serial console", which
  says what was seen).
- A reload over that console, once, with `Session.Reload` from a program
  written for it, not with `icx-apply`: the questions of `reload` and the
  boot as "Serial console" has them, 48.5 s from the `y` to `console going
  online`; after it the saved configuration ran, byte for byte, and a
  port name typed and not saved was gone. The first session after the
  boot logged in 54 s after the reload, among the log messages of the
  ports that came up, failed at its first command and lost its 2 minutes
  of `-command-timeout`; the next one read the switch 3 minutes after the
  reload.
- Read only: an ICX6610 stack on the 08.0.30u router image, from one
  capture, which the tests parse and print back.
- Operational state (`state/`), read only and from captures: the show
  commands of the areas were typed once by hand on the ICX6430 and on the
  ICX6610 stack, and the parsers are tested on what they printed, with
  names and addresses replaced. The gateway read the state of both for
  about two minutes each, without a Set: every area the switch has was
  served, no line was left out as not fitting the model, and a second SSH
  session was admitted beside the gateway's. On the stack that was 136
  interfaces, 3 LAGs, 22 BGP neighbours of a VRF and both units. The
  areas added since (VLANs, spanning tree, neighbours, routes, system,
  multicast, loop detection, and the stack ports, flash and licences of
  the hardware) the gateway read from the ICX6430 alone, in the same way,
  every area at once: each served what the switch printed, and what the
  ICX6430 has none of (routes, `show vrf`, stack ports, licences, LLDP
  while it is off) was served empty and said so. The ICX6610 stack was
  not read again. Longer runs,
  the load and a Set beside the state session are untried (see
  Operational state).

### Assumed, and why

- The lines of a router image: OSPF and OSPFv3 (also in a VRF), BGP, VRFs,
  virtual (`ve`), loopback and GRE tunnel interfaces, a port's IP lines,
  static routes, the router id, `system-max`, `management-vrf`,
  `router-interface`. The ICX6430's switch image refuses them ("Invalid
  input"), so the suite never ran them ("not on this image"), yet the
  fleet's ICX6450s and ICX6610 run the router image and need them. BGP,
  VRFs and `ve` are as the ICX6610 capture prints them; OSPF, GRE and
  loopbacks are typed only in the manuals. Their print form, order,
  removals, prompts and notes are guesses until a router-image switch runs
  the suite (`-kind node -path /router,/ospf,/vrf,/interface/ve,...`).
- Which nodes each kind of image has, beyond what the two captures and the
  ICX6430's refusals show (`conf.OnImage`).
- Lines a manual only types or prints (`icxconf evidence`), where no
  switch showed them; stacks, other models and other releases.
- The texts `sim` prints that no switch showed (see `exec-texts`), and the
  parts of `sim` beyond the model (see Limits).
- Of the serial console, what "Serial console" does not say was seen on
  the ICX6430. `icx-apply` has run against the console of `sim` only,
  through a pseudo-terminal on macOS; the Linux code of the serial driver
  is compiled, not run.

### Never touched by the conformance suite

- Excluded by policy, unless `-allow` names them: AAA, the enable
  passwords, `ip ssh`, the DHCP client, `management-vrf`, `interface
  management`, `global-stp`, single spanning tree, MSTP, global port
  security, stacking, a port's inline power, and a switch image's
  management address, gateways and `management-vlan`. Over the console
  (`-serial`) only AAA, the enable passwords, stacking, inline power and
  `logging console`.
- Excluded by what the starting configuration holds: over SSH the VLAN
  that carries the session, the routing protocols and router id where no
  static route or subnet reaches the peer; every entry that holds a
  secret, the users, a list keyed
  by a secret the switch masks (SNMP communities), the LAGs where a test
  port carries configuration; and what `-exclude` names.
- Run only with `-risky`, last: units that change a list whose entries of
  the starting configuration hold secrets (users, SNMP users and hosts).
- Never done: `write memory`, a reload that runs (the guard is scheduled
  and cancelled), an LACP partner, paging, a syslog message of a change,
  booting into the saved configuration; over SSH a console login and
  `exit` in user EXEC, over the console what needs a second session.

### Open questions only a switch can answer

- Everything of "Assumed" above, on an ICX6450 or ICX6610 on the router
  image.
- `no disable serve` in `ntp` where `disable` is set (the planner types
  `no disable`).
- A host of SNMPv3 (`version v3 <level> <user>`): its line, its removal,
  whether the user must exist; `no snmp-server host <ip> version v1`.
- The syslog text of a change over SSH (`-syslog-listen` needs it).
- `show reload` texts other than those seen, and whether any reload
  command asks for confirmation.
- How IPv6 addresses with a run of zeros print; how a deployed DHCP pool
  prints; what clears `--More--`.
- What other characters of a key become in its encrypted form.
- Whether a port with PoE on by default prints `inline power`.
- What "Serial console" does not say was seen; its last item lists what
  is left to look at, in order.
- Everything under "Guessed" and "To check on the first run against a
  switch" of Operational state.

## Not verified on a switch

### Login, prompts and output

What `session` relies on and `sim` does.

- The prompt is the full hostname, with no truncation, after `SSH@`,
  `telnet@` or nothing on a console. A console shows it only after a line is
  typed. Over SSH the shell starts at the prompt with no further login
  question; seen on the ICX6430, whose `aaa authentication login
  privilege-mode` starts it in privileged EXEC.
  <!-- conformance: prompt -->
- Return is `\r`. The switch echoes a typed line as typed, blanks at its end
  aside, then a line break, also for lines longer than 80 characters (the
  SSH shell asks for a 512-column pty); seen on the ICX6430 for lines of up
  to 230 characters, and for the lines of a banner. Any other echo fails
  the session.
  <!-- conformance: echo -->
- Nothing arrives between commands: no log messages, no extra prompts.
  <!-- conformance: quiet -->
- `enable` asks for a password with a line ending in `Password:` and does
  not echo it; a wrong password leaves user EXEC with an error.
  <!-- conformance: enable -->
- `exit` in privileged EXEC goes to user EXEC; in user EXEC it logs out.
  <!-- conformance: exec-exit -->
- Error lines start with `Error`, `error - `, `ERROR`, `Invalid input`,
  `Incomplete command`, `Ambiguous input` or `Empty string not allowed`
  (all seen on the ICX6430), warnings with `Warning`. Config output of any
  other kind is an error unless it matches a note the grammar gives the
  line (`Notes`, `RemoveNotes`, `OpenNotes`), which the plan step carries
  to `session.Line.Notes`; a line a note matches is a note even where it
  looks like an error (`Error :UDP Port 67 is not programmed` for `no ip
  dhcp-server enable`, which stops the server, seen).
  <!-- conformance: output-classes -->
- `write memory` prints no error line on success. The ICX6430 on 08.0.30u
  prints its prompt again at once and only then `Flash Memory Write (8192
  bytes per dot) .`, `Write startup-config done.` and `Copy Done.`, when the
  write has ended, then its prompt (seen), as `sim` prints them. The
  session waits for `Write startup-config done.` and the prompt after it
  (`SaveDone`) before it reads the saved configuration back: read at the
  first prompt, it lacked the second half of what the switch had saved,
  which printed the saved and the running configuration alike (seen
  once). Seen on the ICX6430, and
  printed so by `sim`: `Invalid input -> <the words after show>` and `Type ?
  for a list` for an unknown `show` command, `error - port ethe <ports> are
  not member of default vlan`. Seen, but not printed by `sim`, which prints
  `Invalid input -> <line>` and `Type ? for a list`: `Error - Invalid input
  5000. Valid range is between 1 and 4095` for a VLAN id out of range. The
  other texts of `sim` are guesses: `Write startup-config done.`, `Error -
  Incorrect password`, `Error: refused: ...` for a config line the model
  refuses otherwise.
  <!-- conformance: exec-texts -->
- The ICX6430 prints `Current configuration:` and `!` before the
  configuration of `show running-config`, and `!`, `Startup-config data
  location is flash memory`, `!`, `Startup configuration:`, `!` before that
  of `show configuration`; after `end` it prints a blank line. `session`
  takes these header lines, and `!` and blank lines, off the front, and
  `sim` prints them. Other headers, of a router image or another model,
  would stay and read as lines without a command. `show configuration` is
  read up to the prompt, not to an `end` line, which a switch that never
  saved may not print.
  <!-- conformance: config-header -->
- A line of EXEC output equal to the full prompt ends a read. `RunningConfig`
  also needs an `end` line, blank lines aside, before the prompt, so only a
  banner holding `end` and then the prompt cuts it short.
  <!-- conformance: running-config-end -->
- Paging is off after `skip-page-display`, which the ICX6430 answers with
  `Disable page display mode`, as `sim` does. Within a session `session`
  does not recognise `--More--`, so with paging on a long command times
  out. Only a console session that finds a display stopped at a line with
  `--More--` ends it: with Ctrl+C, then `q`, then Space for page after
  page (p.39, p.40: "Ctrl+C or Q to cancel", Space for the next page, 23
  lines a page). `sim` pages on its console only, and wipes the stop line
  with a carriage return and blanks, which is a guess.
  <!-- conformance: paging -->
- After `hostname <name>` the prompt shows the new name at once, in the same
  mode, and so does the next prompt of every other session. After `no
  hostname` the switch picks a name; the session takes any prompt with its
  prefix once the switch has been silent for `Settle`. A read that stops for
  `Settle` at a line shaped like a prompt of another name, as after a rename
  by others, makes the session type an empty line, which the switch is taken
  to answer with its prompt, after the rest of the output if the line was
  output. `sim` shows the configured hostname with a grammar, its `Hostname`
  without one.
  <!-- conformance: hostname-prompt -->
- `show version` prints `system uptime is <n> day(s) <n> hour(s) <n>
  minute(s) <n> second(s)` once per stack unit (p.1527 shows minutes and
  seconds); the ICX6430 leaves out a unit whose count is zero (`83 day(s)
  16 hour(s) 31 second(s)`), as `sim` does. The longest is the switch's. The gateway reads it on each new
  session and takes a start more than 30 seconds later than the one it knows
  for a restart, which a unit leaving the stack, or a step of the gateway's
  clock, can feign.
  <!-- conformance: uptime -->
- The scheduled reload (admin guide p.104, not in the command reference) is
  `reload after dd:hh:mm [primary | secondary]` and `reload cancel`, typed
  in privileged EXEC. Seen on the ICX6430, and printed so by `sim`: `reload
  after 00:00:30` schedules a reload in 30 minutes and prints nothing but a
  warning; one reload, shown and cancelled from another session; `show
  reload` prints `No scheduled reload` or `Reload will start 0 days 0 hours
  29 minutes 56 seconds from now`; `reload cancel` prints `Scheduled reload
  cancelled`, or with none scheduled `No scheduled reload`, no error. Both
  commands print `Warning: Console login authentication is enabled, Please
  make sure users are configured` first; `sim` prints it where the
  configuration holds `enable aaa console`, which is a guess at the cause.
  Any output without an error line is taken for success; a confirmation
  question makes the command time out and the guard count as possibly
  pending. Taken as well: a new `reload after` replaces the reload, and it
  boots the saved configuration, as `reload` does (admin guide p.95). A
  text of `show reload` other than these that says "no reload" or "not
  scheduled" reads as none, one with "reload" and a time as one that runs
  after it, any other as unknown. The suite and the gateway use spans only
  and compare no time of the switch's clock.
  <!-- conformance: reload-after -->
- An ICX6430 on 08.0.30u offers the key exchange diffie-hellman-group1-sha1
  alone and has no `ip ssh key-exchange-method`; its `show ip ssh config`
  lists aes-cbc, aes-ctr and 3des-cbc and an RSA 2048 host key (seen). The
  FastIron dialect offers group1 after x/crypto's supported key exchanges,
  and x/crypto's default ciphers, MACs and host key algorithms reach it.
  Which algorithms other firmware needs, and which authentication methods
  it offers, is unknown. `session.PasswordAuth` answers every
  keyboard-interactive question with the password.
  <!-- conformance: ssh-algorithms -->

### Serial console

What `session` does with `Options.Console` set, on a stream of
`session.OpenSerial`, and what the console of `sim` (`Switch.Console`)
does. The first runs over the console of the ICX6430 (08.0.30u, a PL2303
adapter) showed what is said to be seen; nothing else was seen on a
switch.

- The device is opened without waiting for a carrier, raw, at `-baud`
  (9600 unless given), 8 data bits, no parity, one stop bit, no flow
  control, with modem control ignored (`CLOCAL`) and no hang-up at close;
  the speed of the switch is never changed. The boot environment of an
  ICX7450 prints `baudrate=9600` (upgrade guide p.32); that the console
  of an ICX 6xxx runs at 9600 8N1 as shipped is not in these manuals; that
  of the ICX6430 does (seen). A console
  shows nothing until a line is typed; then its prompt has no session
  prefix: the ICX6430 answers Enter with its prompt when someone is
  logged in (seen). With console login enabled (`enable aaa console`,
  p.378) and nobody logged in it answers Enter with `Press Enter key to
  login`, `User Access Verification` and `Please Enter Login Name: `, then
  asks `Please Enter Password: ` and prints `User login successful.` (all
  seen; the first three are in the admin guide, p.83); `Press <Enter> to accept and continue the
  login process....` (`banner motd require-enter-key`) gets an empty line.
  The session answers a line ending in `login name:`, `username:` or
  `login:` with `-user` and one ending in `password:` with its password,
  twice at most. A login with an empty name and an empty password is
  answered `User login failure.`, with a log message `Security: Console
  login by user  failed`, and `Press Enter key to login` again (seen
  after the boot, below); that a wrong name or password is answered the
  same is a guess of `sim`. A console
  login on the ICX6430 lands in privileged EXEC (seen), as `sim` has it
  with `aaa authentication login privilege-mode`.
  <!-- conformance: console-login -->
- The console is in the state the last user left. The session listens
  until the console is silent (`Settle`), types Ctrl+U and an empty line,
  and acts on the last line shown: a prompt in any mode (it leaves config
  mode with `end`, enables from user EXEC), a paged display (above), a
  login question, an open `enable` question (the empty line answers it),
  anything else another empty line once the console has answered one
  (with a prompt, a login question, a paged display or a line that asks
  for Enter); a console that has not may boot (`reload`, below). Taken from the command reference
  (p.39, p.40) and never tried: that Ctrl+U deletes a line half typed
  without running it, and what it echoes; that Ctrl+C "displays a fresh
  command prompt". The session types Ctrl+C at a paged display, and when
  it closes after a failure, never before it saw a prompt. Not handled: a
  console in the middle of a text of several lines (a banner), where an
  empty line gives no prompt and the session fails. A console at the boot
  monitor (`BOOT MONITOR>`, upgrade guide p.39, not seen) fails the session
  as in an unexpected mode; it is booted by hand.
  A serial line cannot tell silence, so the session takes `Settle` without
  output for it (500 ms unless given). A console that answers an empty
  line, or the answer to a login question, later than that is typed
  nothing until it answers; one that never answers is typed the next
  empty line after 20 s without output (below), so a console that lost
  the first one costs that long. The session reads past the prompts that
  answer the lines typed in vain before the echo of its first command,
  and at `Close` waits for the echo of `exit` and `end` instead of taking
  silence for a console logged out; a notice behind the prompt that
  answers `exit` reads as a console logged out there, and leaves it in
  user EXEC (as `sim` prints the notices of a boot). Not handled: a
  console left at a paged display that answers late, whose
  answers to Ctrl+C, Q and Space are no prompt after a line end (`reply
  does not follow the command`); silence longer than `Settle` in the
  middle of an answer, which ends that read early. The tests that run over
  a pseudo-terminal (`internal/conformance`, `internal/applycli`) set
  `Settle` to 500 ms, as the tests of `session` do, and start at a paged
  display or a login: a machine that stalls the test binary for longer
  than that at the wrong moment fails them there
  (`TestRunOverSerialDevice` with `known/console-logout differs` or at its
  first login). With 50 ms that happened under Bazel at a load average
  above 300; at 500 ms they held at a load average of 160, as they did with
  50 ms, and were not tried higher.
  <!-- conformance: console-states -->
- The console session outlives the program. `Session.Close` logs it out:
  `end` from a config mode, then `exit` until one was typed in user EXEC
  or no prompt answers; after a failure Ctrl+C, Ctrl+U and an empty line
  come first. It warns where a prompt still shows. On the ICX6430, whose
  console asks for a login, `exit` in privileged EXEC and then in user
  EXEC logs the console out (seen). What `exit` in user
  EXEC does on a console without a login (`sim`: the console waits for a
  line and shows `>` again), and what it prints with one (`sim`: `Press
  Enter key to login`), are guesses. A program that is killed, or loses
  power, leaves the console as it is: logged in, possibly in config mode.
  A console idle timeout (`console timeout`, p.274) that logs the session
  out fails the next command, and the next session logs in again.
  <!-- conformance: console-logout -->
- Output nobody asked for. Seen on the ICX6430 with `logging console`:
  log messages (`SYSLOG: <14>...`) of the console login and logout, of
  port changes and of `running-config was changed by ... from console`,
  also in the middle of the output of a command; and lines that do not
  start so (notices). `PoE: Power disabled on port 1/1/4 because of admin
  off.` came about 80 ms after the prompt that followed `disable` in the
  port, then an empty line, then the same text as a log message (`SYSLOG:
  <14>... <host> System: PoE: ... admin off. `, with a blank at its end):
  all three between the Enter of the next line and its echo, which came
  whole after them. `STP: VLAN 5 Designated-protect port 1/1/4,
  inconsistent sta...` came once inside an answer; whether a log message
  repeated it was not looked at.
  After a boot the console printed 88 log messages in the 70 s from
  `console going online`, of spanning tree (`STP: VLAN 5 Port 1/1/7 STP
  State -> LEARNING (DOT1wTransition)`), of links, of PoE and at the end
  of NTP; it sent for up to 2.1 s without a pause of half a second, and
  paused for up to 12 s. Each of the 98 messages of that run was a line
  end, the message with a blank at its end, and a line end (`\r\nSYSLOG:
  <14>... \r\n`), wherever the console stood: 94 after a whole line or
  another message, which leaves an empty line before the message; three
  at a prompt or a login question, which the switch did not show again;
  and one, with nine more behind it, after the first eight characters of
  an echo, which the switch went on with after them (`skip-pag`, the
  messages, `e-display`).
  The notices of that boot (`PoE Info: Adding new 54V capacity ...`,
  `PoE: Power enabled on port 1/1/1.` before the log message that repeats
  it, `Stack unit 1 PS 1, Internal Power supply detected and up.` after a
  line end of its own) came 3, 15, 21, 24 and 26 s after `console going
  online`, each while the console stood at the start of a line.
  The session takes each log message out of what it reads with both its
  line ends, at login, in an echo and in an answer, and logs it: what is
  left is the text without the message, whether it stood after a line or
  in one, so an echo or a line of output that messages cut in two is
  whole again. Only an echo was seen cut; that a line of output is cut
  the same way is taken from the framing, which was the same in all 98.
  A message without the line end before it is not taken out; where its
  mark stands in a line of `show running-config` or `show configuration`
  the read fails (`a log message of the console stands in the
  configuration`) instead of returning the line. Not seen, and not
  handled: a message that the console wraps or cuts short.
  At login anything before the prompt is ignored (boot messages, a
  banner); a notice after the line the console waits at gets an empty
  line. Before each line typed, the session takes what the console
  printed since the last prompt, logs it as a warning and drops it. The
  echo of a line on a console is the first whole line equal to the typed
  one, alone or behind the session's prompt; the whole lines before it
  are logged and dropped. An echo a notice cuts in two, or one with a
  character missing, is no such line: the session fails (`reply does not
  follow the command`) once the console has paused for `Settle` after a
  prompt, or after `-command-timeout` without one. Log messages after
  the prompt do not hide it, and they count as output for that pause:
  the switch prints what it owes only after them, as it did with the
  rest of the echo above. Within an answer the session drops a line
  whose text one of the log messages printed with it ends with, behind
  the host name or `System: ` after it: a notice, not output of the
  command. Where the output of a config line holds a line of no known
  kind, the session listens until the console is silent (`Settle`) and
  takes the log messages that came after the prompt for the same. A line
  that reads as an error is never dropped. Over SSH none of this applies.
  Not told apart from output: a notice no log message repeats (without
  `logging console`, or of a kind the switch does not log, as `PoE Info:
  ...`), which fails a config line as refused although the switch took
  it, and stays in the output of a show command, as does one whose log
  message comes after the prompt of a show command; in a configuration
  read it is a line the grammar does not know. A notice that cuts a line
  of output in two fails the command or stays in it: where the switch
  prints a notice that falls due in the middle of a line was not seen.
  Not handled: a message before the question of a line that asks for
  more lines (a banner), which is taken for the question; one after a
  line that is not echoed (a password); log messages while the session
  waits for the prompt of a host name that changed. `sim` prints the
  log message of `disable` in a port, and the PoE notice with its log
  message before the next echo, with `ConsoleNotices`; the user it names
  on a console without a login is a guess. With `ConsoleBaud` its
  console keeps the time of a serial line and prints the messages and
  notices of that boot after a reload, the messages wherever they fall,
  the notices between two of its writes, which is a guess. `icx-apply`
  does not refuse a switch with `logging console`; the suite excludes
  the line.
  <!-- conformance: console-output -->
- A line is typed at once and its echo checked after the prompt: a
  character the console drops (it has no flow control) runs a line other
  than the one meant before the echo tells, and the session fails then.
  Nobody has seen whether the console drops characters of a line of up to
  250 at 9600 baud, how it echoes a line longer than its 80 columns (over
  SSH the terminal is 512 wide), or whether it wraps output. A command
  may take `-command-timeout` in all, 2 minutes over the console unless
  given: 9600 baud prints about 960 characters a second, so a
  configuration of more than about 100,000 characters needs a longer one;
  `show running-config` of the ICX6430 took about 5 s (seen).
  The timeout does not grow while output still comes.
  <!-- conformance: console-line -->
- `reload` (`Session.Reload`, used by `icx-apply -reload=true` only).
  Seen on the console of the ICX6430, in one run: after the echo the
  switch prints `Warning: Console login authentication is enabled, Please
  make sure users are configured`, as for `reload after`, and asks `Are
  you sure? (enter 'y' or 'n'): `. It takes `y` without a line end and
  echoes it with one. With a running configuration that is not saved it
  then asks, on two lines, `Running Config data has been changed.   Do
  you want to continue` and `the reload without saving the running
  config? (enter 'y' or 'n'): `; the `y` to that it does not echo, and
  5.6 s later come `The system is g`, `Sent SIGTERM to all processes`,
  `Sent SIGKILL to` and the boot. `Rebooting(0)...` (L3 guide p.560) did
  not come; `sim` prints it over SSH only, where nothing was seen. The
  session answers a question that names the configuration or saving with
  `n` and fails the command, unless it is told that what is not saved may
  be lost; the warning names neither (`configured` is no such word).
  The boot, timed from that `y`: `Enter 'b' to stop at boot monitor:`
  after 8 s, `Booting image from Primary` after 9 s, the check of the
  image and `Uncompressing Image...` from 18 s, `Starting the FastIron.`
  after 37 s, then a line `OS>Unable to set the kernel wall time` and
  1.5 s of silence, `Parsing Config Data ...` after 43 s, and `System
  initialization completed...console going online.` after 48.5 s, with
  the text of `show version` and `Press Enter key to login` after it. The
  saved configuration ran then, and a change typed and not saved was
  gone. The line with `OS>` is no prompt, as it goes on; a console that
  stopped for `Settle` right after `OS>` would read as the user EXEC
  prompt of a host `OS`, which was not seen.
  Seen of the keys typed into that boot, Enter and one Ctrl+U: none
  stopped it (the boot code is taken to stop for `b` only, upgrade guide
  p.31; what it shows after `b` was not looked at). Those typed before
  the kernel ran, 27 s after the `y`, went nowhere. Each Enter from then
  on the kernel answered with a line end until `Starting the FastIron.`,
  and the switch kept every one, 15 in that run: once online it took them
  as five logins with an empty name and password, each refused with a log
  message, before the session logged in. One line kept only starts the
  login, a second is an empty name.
  So over the console the next session, which waits out the boot, types
  one line into it: Ctrl+U and an empty line once the console has been
  silent for `Settle`. While nothing answers that line as a console that
  is up does, it types the next when the boot has printed `console going
  online` and paused for `Settle` (5 s later where the switch may have
  kept the first: no `booting the kernel` came after it, and no login
  question comes by itself), or after 20 s without any output, where the
  boot seen paused for 9 s at most, and for 8.4 s once it kept keys;
  `-command-timeout` ends the attempt, and `icx-apply` tries again every
  `-retry` until `-reload-wait`. A console that never prints, as that of
  a switch without power, gets Ctrl+U and six empty lines in 2 minutes.
  Against `sim` no login fails for a session opened at any time of the
  boot (`TestConsoleOpenedDuringBoot`). Guesses: that the switch acts on
  one line kept as on the first of 15, and within those 5 s; that another
  model pauses for less than 20 s once its kernel runs, where a second
  line kept costs one failed login; and the two texts, which another
  release may print otherwise: without `console going online` the session
  gets in 20 s after the last message of the boot. The session reads past
  the prompts that answer lines typed in vain before the echo of its
  first command, as many as it typed.
  The first session after a boot types into the log messages above
  ("Output nobody asked for"). `icx-apply` waits for no silence before
  it: the messages came for 70 s with up to 12 s between two, so a wait
  that is bounded ends among them, and the session takes them out of
  what it reads. A session that fails there all the same does so `Settle`
  after the console pauses, and the next attempt follows it. A notice of
  the PoE controller that falls in the answer to a config line in that
  minute fails the line as refused (above); the run is then started
  again. `icx-apply` takes the switch for restarted when its uptime grew
  less than the time that passed. `sim` with `ConsoleBaud` plays this
  boot, its keys and its messages
  (`TestApplyWithReloadIntoTheLogMessages`).
  Not seen: the boot monitor; a reload on a console without a login,
  where what becomes of the Enter kept is a guess of `sim` (prompts);
  another model; `icx-apply -reload=true` itself, and `reload` over SSH.
  Done on the ICX6430: `icx-conformance -serial <device> -dry-run`, the
  named checks of the console and the node checks of the test ports.
  Left to look at, in this order, each with `record` or the transcripts
  of `-out`: the dry run from a console left in config mode, at a
  `--More--` and with a line half typed; `icx-apply -dry-run`;
  `icx-apply -save=false` of a small configuration; then `-reload=true
  -save=true` with `jumbo`.
  <!-- conformance: console-reload -->

### Modes

- `sim` with a grammar enters every block and names its mode as the grammar
  does (`Prompt`; one with a `*` in it as `sim` without a grammar does
  where it knows the line, else with the speed of a 1G port, `1000`), or
  makes one up from the node and its keys (`config-bgp`, `config-ethernet-1/1/1`);
  without one it enters `interface ve`, `interface ethernet` (always
  `config-if-e1000-<port>`, as the ICX6430 names a 1G port), a named IPv4
  access list (`config-ext-nacl`, seen; `config-std-nacl`) and `vlan` only.
  A block without keys of its own and without a prompt inside a port it
  names after the port. Either way a mode-entering command typed in another
  sub-mode switches to it, and `no tagged` or `no untagged` that leaves a
  VLAN without ports goes back to config mode.
  <!-- conformance: sim-modes -->
- The prompts in the grammar are from manual examples: `config-vlan-<id>`
  (p.1712, seen on the ICX6430), `config-ipv6-access-list <name>` and
  `config-ipv6-RAG-policy <name>` (seen), `config-vif-<id>` (L3 guide p.562), `config-vrf-<name>`
  (p.1716), `config-lag-<name>` (p.678), `config-ntp` (p.954). Seen on the
  ICX6430 and named with a `*` for the speed of the port, which the grammar
  does not know and a session takes as any word without a hyphen:
  `config-if-e1000-1/1/4` for `interface ethernet`,
  `config-port-security-e1000-1/1/4` for a port's `port security`; and
  `config-vlan-3001-webauth`; a named IPv4 access list shows
  `config-ext-nacl` for an extended one, without its name, which the
  grammar names `config-*-nacl` (`config-std-nacl` for a standard one is a
  guess). The manual is not of one mind, or the name
  needs more than the keys, for `router bgp` (`config-bgp`, L3 guide p.358;
  `config-bgp-router`, p.1086), its address families (`config-bgp-ipv6u`,
  `config-bgp-ipv4u-vrf`, p.88), a VRF address family
  (`config-vrf-<name>-ipv4`, p.87) and `stack unit` (`config-unit-1`, stacking
  guide p.115; `config-stack-1`, p.30): a plan step
  there only says that the prompt changes.
  <!-- conformance: mode-prompts -->
- `address-family ipv4 unicast` under `router bgp` keeps the prompt of
  `router bgp` (L3 guide p.425), so its step asks for no change; the IPv6
  family's own prompt is not checked either.
  <!-- conformance: bgp-af-prompt -->

### How the switch takes a change

`plan` plans against `conf.Config`, which follows the annotations of the
grammar. An item with a page is the manual's; the rest are guesses.

- A command already in the configuration is rejected as a duplicate; a new
  value where the command adds takes `no` and the old value first ("can only
  assign one primary ip address per subnet"); a rejected mode-entering
  command leaves the lines after it in the outer mode (seen on the ICX6430
  for `vlan 5000 by port`). `!` changes nothing, though it is no comment
  (admin guide p.97): seen on the ICX6430 at the top of config mode, taken
  to stay in a block too. The ICX6430 takes `no vlan <id>` for a VLAN it
  lacks without a word; the model takes the removal of any block or entry
  that is not there so, but that of an SNMP host ("error: cannot configure
  trap host", seen; `RemoveAbsent`). The removal of a value, a flag or a port it lacks is
  refused, untried; a plan types none of these. Seen on the ICX6430 and
  marked (`Repeats`, or a refusal in its words): it refuses `ip dhcp-server
  enable` ("DHCPS: DHCP Server is already enabled"), `multicast limit`
  ("Already Configured Multicast on this port"), a logging host ("Error -
  duplicate log server: <ip>, udp port 514"), a rule of a numbered access
  list ("Error: Duplicate entry for aclid 51"), `snmp-server group`
  ("Error: Access Entry already exists."), `snmp-server view` ("View
  already exists", "Error: Create SNMP view failed."), `dual-mode` ("Port
  1/1/4 has already been configured as dual mode on VLAN 1") and a secure
  address ("MAC Address 0000.5e00.5301 already exists on Port 1/1/4, VLAN
  5", "Error - Could not add Secure MAC to port 1/1/4"), an excluded
  address of a DHCP pool ("Error - Duplicate excluded IP address <ip>"),
  and a default router, name server or NetBIOS server a pool holds ("Error
  - Default router Ip address <ip> already configured", "Error - Name
  server ...", "Error - netbios server ...") typed again, and
  takes again a cause of `errdisable recovery`, a level taken off `logging
  buffered`, a port of `multicast router-port`, `use-radius-server`,
  `unknown-unicast limit`, a value of `pass-through`, `ip dns domain-list`,
  a trap turned off, the ports of `dot1x enable` and `mac-authentication
  enable`, `ip arp inspection vlan` and `ip dhcp snooping vlan`; `tagged`
  and `untagged` typed again it answers "Port(s) ethe 1/1/4  are already a
  member of VLAN 3001". It refuses an NTP server or peer typed again
  ("Error: The server/peer association entry is already present"), an NTP
  key id ("Error: The key id 80 is already present") and an SNMPv3 user
  ("Error:  User already exists."), and takes `ip dns server-address` typed
  again, passing over the servers it holds. It refuses `jumbo` typed where
  it is set ("System already in Jumbo Mode!"). A logging host is a server by its address and its port: `logging host
  <ip> udp-port <n>` for an address it has with another port is a second
  server, and the grammar keys a host by both, the port 514 where none is
  printed.
  <!-- conformance: duplicates -->
- Typing a command again overwrites its value (`Overwrites`): from the
  manual `local-as` (L3 guide p.360, p.363) and a user's password (security
  guide p.43).
  <!-- conformance: overwrites-manual -->
- Seen to overwrite on the ICX6430: `port-name`, `voice-vlan`, a port's
  `raguard`, `maximum-preference` of an RA guard policy, `radius-server
  key`, `tacacs-server key`, `radius-server timeout`, `logging facility`,
  `logging buffered`, the `maximum` of a port's port security and the
  minutes of its `violation restrict`, a VLAN's `spanning-tree priority`
  and `multicast version`, `errdisable recovery interval`, `reauth-period`,
  `auth-default-vlan`, `restricted-vlan`, `critical-vlan`, a port's
  `authentication timeout-action critical-vlan <vlan>`, `max-hw-age`,
  `max-sw-age`, `dot1x max-req`, `max-reauth-req` and timeouts,
  `mac-authentication password-override`, a port's `authentication
  max-sessions`, `disable-aging`, `dos-protection mac-limit` and `dot1x
  port-control`, `console timeout`, `ip multicast query-interval`,
  `version` and `leave-wait-time` and its mode (`passive` over `active`),
  `snmp-server enable vlan` (one VLAN, the new one printed where the old
  one was), `loop-detection-interval`, `radius-server retransmit`,
  `snmp-server contact`, `location` and `enable traps holddown-time`,
  `mac-age`, NTP `master stratum`, NTP `disable` over `disable serve`
  (seen; the other way round the switch keeps `disable` without a word,
  seen, which the model does, `Keeps`, and a plan types `no disable`
  first), a VLAN's `spanning-tree 802-1w priority` (with ports and
  802.1W), a port's `authentication fail-action restricted-vlan` and
  `reauth-timeout`, a DHCP pool's `domain-name`, `next-bootstrap-server`
  and `bootfile`, an `snmp-server host` line with another community, and
  a `tacacs-server host` and a `radius-server host` line, which replace
  the options they leave out but a key (`Stays`). A DHCP pool's
  `dhcp-default-router`, `dns-server` and `netbios-name-server` add the
  addresses typed to those of the line (`Members`); `no` with all of them
  takes them all away, with one of them that one (seen for each), and so
  do `ip dns server-address` (seen: the servers typed after those held,
  those held passed over, `no` with one server takes that one), whose
  order is the order of asking: a plan removes the servers after the first
  difference and types them again (`Ordered`). A user typed again without `privilege` loses it:
  a line that is an entry of its own and overwrites replaces the values it
  leaves out. `use-radius-server` adds a server. Guessed to overwrite as
  well: the other lines of a port's flexible authentication, `hostname`,
  `system-max`, `priority`, `lacp-timeout`, `speed-duplex` (its check typed
  `101-full`, which the ICX6430 refused as no speed; the values are those
  of p.1585 now), the action of port security's `violation` (the ICX6430
  answers `no violation restrict` with `Type "violation shutdown" to switch
  to the other mode` and keeps it), `ip router-id` in a VRF, `neighbor ...
  remote-as`, the name of a VLAN (`vlan <id> name <name> by port`), a
  banner, the `lease` and `network` of a DHCP pool (the switch gives a new
  pool both, and the L3 guide types them after its line, p.87). Every other
  value gets `no` and the old value first, among them `primary-port`,
  `router-interface`, `vrf forwarding`, `stack mac`, `stack-port`.
  <!-- conformance: overwrites -->
- A value in the line of a list entry that does not overwrite changes by
  removing the entry and making it again with its content: the distance of
  `ip route`, the methods of `aaa authentication`, the type and id of a
  `lag`, `max-route` of a VRF address family, the ports of `stack-trunk`.
  <!-- conformance: entry-values -->
- Removal lines that are not `no` and the line: `enable` for `disable`
  (p.339, p.387), `no speed-duplex` (p.1585), `no priority` (p.991), `no
  stack-port` (p.1594), `no vlan <id>` (L2 guide p.345, seen), `no lag <name>`
  (p.678, the rest optional), `no neighbor <ip> remote-as` (p.927), `no area
  <id> range <prefix>` (L3 guide p.237).
  <!-- conformance: removal-lines -->
- These exist in the form the planner types: `no vrf <name>` (p.1716), `no
  ntp` (p.954, seen: it removes the block), `no router bgp` (L3 guide p.358), `no address-family ...
  unicast vrf <name>` (p.88), `no router-interface ve <n>` (p.1087), `no
  stack-trunk <a> to <b>` (p.1601), `no stack mac <mac>` (p.1592), `no stack
  enable` (p.1591), `no hostname <name>` (p.461), `no ip dns server-address
  <addresses>` (p.509), `no aaa authentication ... <methods>` (p.60), `no
  primary-port <port>` (p.990), `no lacp-timeout <value>` (p.677), `no
  tagged`/`no untagged` with the ports (p.1645, p.1692), `no redistribute
  <source>` (p.1060), `no ipv6 address <prefix>` (p.605).
  <!-- conformance: removal-forms -->
- Removal lines typed without the value: `no auto-cost
  reference-bandwidth` (p.153), `no default-information-originate` (L3 guide
  p.253), `no authentication fail-action restricted-vlan` (p.123), `no
  radius-server key` (seen on the ICX6430), `no snmp-server host <ip>` for
  a host of v1 (seen; see SNMPv3), `no tacacs-server host <ip>` (seen);
  guessed: `no tacacs-server key`, `no radius-server host
  <ip>`, `no ip
  ospf authentication-key`, `no enable <level>-password`, `no
  mac-authentication password-override`, `no inline power`, `no banner
  <kind>` (p.163 types the text after it). Typed with the value: `no
  local-as`, `no ip router-id` in a VRF, `no system-max
  ip-route-default-vrf`.
  <!-- conformance: manual-removals -->
- `ip dhcp-client disable` and `global-stp` are in no manual; their removal
  is `no` and the line.
  <!-- conformance: unmanualled-removals -->
- What the removal lines remove: `no neighbor <ip> remote-as` the whole
  neighbor, in both address families; `no lag <name>` a deployed LAG
  without `no deploy` first; `no username <name>` (shown for the local user
  database only, p.1700; seen to remove a user on the ICX6430).
  <!-- conformance: removal-scope -->
- `no router-interface ve <n>` leaves the configuration of `interface ve
  <n>` alone, and `no vrf <name>` that of the interfaces in it; the planner
  removes these first, so it matters only when a virtual interface moves to
  another VLAN in one plan. The manual says `no vrf` removes the addresses
  of its interfaces (L3 guide p.564).
  <!-- conformance: removal-side-effects -->
- No command is known that takes the name off a VLAN; the planner refuses
  such a change (`ErrUnreachable`).
  <!-- conformance: vlan-name -->
- `rd` cannot be changed or removed once set (p.1053): the planner refuses
  (`Once`); the VRF has to be removed and made again by two plans.
  <!-- conformance: rd-once -->
- Always there, entered and never created or removed, and not printed
  without content (`Fixed`): `stack unit`, `interface ethernet`, `interface
  ve` once a VLAN names it, `vlan 1` (the default VLAN is "not
  configurable", L2 guide p.368), the two address families of `router bgp`
  without a VRF. Removing such an entry removes its content; one with
  nothing beyond its own line counts as absent, so the name of VLAN 1 alone
  is no difference.
  <!-- conformance: fixed-blocks -->
- `vrf forwarding` and `no vrf forwarding` remove all addresses of the
  interface and print a warning (L3 guide p.562, p.564); the planner sets
  them again after either (`Clears`).
  <!-- conformance: vrf-forwarding -->
- On a loopback or a tunnel `vrf forwarding` is taken to drop all IP lines as
  on a virtual interface, and on any of them the OSPF lines and access
  groups go with the addresses ("reconfigure the IP address and interface
  properties", L3 guide p.562).
  <!-- conformance: vrf-forwarding-kinds -->
- A port untagged in a VLAN other than the default one is in no other: the
  switch takes it into another VLAN only after `no untagged` (seen on the
  ICX6430 for `tagged`: `error - port ethe 1/1/4 to 1/1/6 are not member of
  default vlan`; taken to hold for `untagged`). A port of several VLANs is
  tagged in each, its untagged VLAN set by `dual-mode <vlan>` (L2 guide
  p.302, p.415). The model refuses such a line, so the planner refuses a
  desired state with such a port; it removes before it adds, so a port
  moves from one VLAN to another in one plan. `no tagged` or `no untagged`
  that takes the last port out of a VLAN leaves its mode for config mode
  (seen twice; with ports left it stays, seen), which the model does
  (`RemoveLeaves`): the plan enters the VLAN again for a line that follows.
  <!-- conformance: vlan-membership -->
- Ports are added to and removed from a deployed LAG with `ports` and `no
  ports` (p.982, L2 guide p.143); the primary port of a deployed LAG cannot
  be removed (L2 guide p.146), which the planner does not know.
  <!-- conformance: lag-ports -->
- The switch lists an IPv6 neighbor under `address-family ipv4 unicast` as
  `no neighbor <ip> activate` by itself (L3 guide p.437).
  <!-- conformance: bgp-cross-listing-manual -->
- The capture shows that listing in both directions: for every neighbor
  with `remote-as` in one address family of a VRF, the other family of that
  VRF, if configured, gets `no neighbor <ip> activate`, which goes with the
  neighbor. The planner types nothing for it, a client need not write it,
  and `plan.Verify` skips it; an entry of the other family with `activate`
  off and nothing else is always taken for one, and activating a neighbor
  in the other family is not modelled. Whether the switch makes the other
  family by itself to hold these lines is unknown; `sim` does not.
  <!-- conformance: bgp-cross-listing -->

### Notes on success

A note the grammar does not allow stops a change, which is then taken back.

- From the manuals: `system-max` ("Reload required.  Please write memory and
  then reload or power cycle.", and for the `*-route*` values the totals and
  `ip-route:` lines, L3 guide p.557, p.560); `router bgp` without
  `local-as` ("BGP4: Please configure 'local-as' ...", L3 guide p.358); `no
  router bgp` ("router bgp mode now disabled ...", L3 guide p.358, over two
  lines there); `no router ospf` and `no ipv6 router ospf` ("... mode now
  disabled. All ospf config data will be lost when writing to flash!", L3
  guide p.232, p.291); `stack enable` ("Enable stacking. This unit actively
  participates in stacking", p.1591); `stack-port` with one port ("Set only
  one stacking port <port>", p.1594); `enable acl-per-port-per-vlan` (the
  reload note with one blank after "required.", security guide p.399,
  p.404; either spacing is allowed). Seen on the ICX6430: `logging
  buffered` and its removal print the reload note, and the setting is
  marked to take effect after a reload; `tagged` and `untagged` print
  "Added tagged port(s) ethe 1/1/4 to port-vlan 3001." (p.1712 and L2 guide
  p.383 print "added untagged port ...", which is allowed too), and their
  removal "Deleted tagged port(s) to port-vlan 3001." where it leaves the
  VLAN without ports, else nothing; `ip arp inspection vlan` warns
  "Warning: ARP entries already learned on VLAN 3001 will be flushed.";
  `ip multicast age-interval` of no multiple of 20 prints "Membership time
  must be multiple of 20. Changed to 160", which the grammar never types;
  an NTP server or peer with a key id the `ntp` block does not hold warns
  "Warning: The key string is not configured for key 80." and, indented,
  "This command will not be effective until the key is configured";
  `jumbo` prints "Jumbo mode setting requires a reload to take effect!" and
  `no jumbo` "Jumbo mode setting changes requires a reload to take
  effect!"; `no web-management https` prints "Note: ip ssl client continues
  to be in enabled mode if enabled", `web-management https` nothing.
  <!-- conformance: success-notes -->
- Guessed or left out: `stack-port` with two ports, `no stack enable`, `no
  system-max` and `system-max` values other than routes print nothing but
  the notes above; the note of `stack-port`
  with one port is allowed for two as well, since a note belongs to the
  command; `no router bgp` may print its note on one line or two; `jumbo` is
  allowed the reload note beside its own (the ICX6430 did not print it),
  `no jumbo` its own alone; `no router ospf vrf <name>` and `no ipv6 router
  ospf vrf <name>` that of the router without a VRF.
  <!-- conformance: guessed-notes -->

### SSH credentials (Credentialz)

`device/credentials.go` and `sim/keys.go`. Seen on an ICX6430 on 08.0.30u
over SSH, through the gateway: an SCP to `sshPubKey` replaces the client
keys, `show ip client-pub-key` prints them in RFC 4716 with their comments
and 70 columns, and neither is in the configuration; a login of the account
the gateway uses works with a 2048-bit RSA key it copied and stops once the
key is copied back out; RSA keys of 3072 and 4096 bits are stored but log
in to nothing, and a file that starts with one of 4096 is not taken at all
(the copy succeeds, the list stays); `ip ssh pub-key-file remove` prints
"Removing public key , please wait..." and "Successfully deleted";
`crypto key zeroize dsa` without a DSA key prints nothing, with one it
ends no session. `crypto key generate rsa` refuses while a key is there;
`crypto key zeroize rsa` ends every SSH session at once, and the lines sent
after it with them. Not seen:

- Client keys: which other accounts a key logs in to (the gateway takes
  the switch to hold one list for all of them); that ECDSA and Ed25519 keys
  are refused, as the gateway refuses them; more than 16 keys.
  <!-- conformance: ssh-client-keys -->
- Host keys: what the console prints for the zeroize and generate lines.
  <!-- conformance: ssh-host-keys -->

### Reloads and stacking

- `system-max` needs `write memory` and a reload (p.1625), and its `no` form
  takes the value; so do `jumbo` (L2 guide p.396) and `enable
  acl-per-port-per-vlan` (security guide p.399). `priority` of a stack unit
  does not reach the active controller before the next reset (p.991).
  <!-- conformance: reload-settings -->
- Everything else about stacking takes effect after a reload only (`Reload`
  on `stack`). `stack-port` "should not be used on a live stack" (p.1594)
  and a `stack-trunk` has to go before its `stack-port` changes (stacking
  guide p.52); the planner removes the port before the trunk and adds the
  trunk before the port, as the switch prints them, either of which may be
  the wrong way round.
  <!-- conformance: stacking -->
- `module` lines are read-only, though the manual lets them be typed to
  provision a unit (stacking guide p.29).
  <!-- conformance: module-provisioning -->

### Secrets

- A user's password prints as `.....` (seen on the ICX6430), as do the
  enable passwords, a guess, and an SNMP community (seen).
  <!-- conformance: secret-mask -->
- A key typed in clear text prints as an encryption digit and the encrypted
  string: `radius-server key 2 $<encrypted>` and `tacacs-server key 2
  $<encrypted>` on the ICX6430 (`radius-server key 1 ...`, security guide
  p.200; `ip ospf authentication-key 2 ...`, L3 guide p.238), and
  `mac-authentication password-override 1 $<encrypted>`, after the digit 1
  (seen), and a TACACS+ host's `key 2 $<encrypted>` (seen). Taken to print
  the same: the keys of RADIUS hosts, the OSPF keys and NTP authentication
  keys; the community of an SNMP host prints masked (`.....`, seen). Seen
  on the ICX6430 for two keys, each printed in both forms: the string after
  `2 $` is the string after `1 $` in base64, and a key prints the same each
  time it is typed. The string after `1 $` has one character for each of
  the key's, the same one for a character wherever it stood in the two
  keys; `conf.SameSecret` holds the characters of those keys only, so that
  a key in clear text made of them, or in either encrypted form, is
  compared with what the switch prints, and a plan does not type it again
  when it is the same. What other characters become, and whether a
  character becomes the same one at every position, is not known, so a key
  with another character is typed on every run. `conf.Config` and `sim`
  print the grammar's mask of the node (`2 $.....`, `1 $.....`) in its
  place, and the suite reads every encrypted value of such a node as that.
  A value in the encrypted form is kept and printed as it is, and typed back
  so, assuming the switch takes it. How `enable super-user-password` prints
  is not known; it is taken to change by being typed again, like a user's
  password.
  <!-- conformance: encrypted-keys -->
- An SNMP community is a list entry keyed by its name, which the ICX6430
  prints masked (`.....`, typed so at admin guide p.161), a new one too, so
  that two communities read as one; `conf.Config` and `sim` print it so, and
  no line names an entry by the mask (`conf.ErrMaskedKey`): such an entry
  cannot be removed by a plan from what the switch prints. One line per
  community: read-write replaces read-only (p.1546). The ICX6430 prints
  `snmp-server community ..... ro "default"`, a word in double quotes where
  the manual has the ACL (`[view <name>] [<acl>]`). Tried by hand on it, on
  the community it held: the word typed without quotes prints as `ro ""`,
  typed in quotes as typed (and replaces a view), `view default` prints as
  `ro view default`, and a community typed without a word prints
  none (`snmp-server community public ro`, removed again by `no snmp-server
  community public ro`). So the word is no view; what it is (an ACL name, a
  quoted string of some setting) is not known. The grammar holds it with its
  quotes and types it so (`acl`, a word in double quotes). The removal is
  typed without it: on the ICX6430 `no snmp-server community ..... rw
  "default"`, for a community it lacked ("Error - cannot find community
  ....."), cleared that word of the one it had, which then printed `ro ""`,
  and `no snmp-server community ..... ro ""` is refused ("Empty string not
  allowed!").
  <!-- conformance: snmp-community -->
- SNMPv3: the ICX6430 prints a user as `snmp-server user <name> <group> v3
  encrypted auth md5 <digest> priv encrypted des <digest>`, which the
  grammar takes to be typed back as it is (admin guide p.155, p.161). A
  client states the keys as passwords or the mask, never as digests; a
  password is typed `auth md5|sha <password> [priv des|aes <password>]`
  (admin guide p.155) and compared with the digest held (see "Guessed"
  under "Operational state"). A user whose line changes is removed with
  `no snmp-server user <name> <group> v3` and typed again. A
  group prints its views `read`, `write`, `notify`, with `none` for a view
  not given, where the manuals type `notify` first; a host `version v3
  <level> <user>`. Seen on the ICX6430: users print by the length of the
  name, then by name (the user of the starting configuration, of a shorter
  name, then `conftest` and `conftest2`, the last two typed the other way
  round), as the groups; a group of v3 typed without a level prints
  `noauth` (seen twice; `Fills`); an SHA digest of 32 hexadecimal
  digits is refused ("Error:  Auth key has to be 40 hex characters long."),
  the model refuses an MD5 one of other than 32 too, a guess. An AES
  privacy password of more than 16 characters is refused ("Priv password
  cannot be more than 16 characters") (seen), and the model refuses it too,
  for DES as well, a guess. Seen on the ICX6430: a security level in a group of v1 is
  refused ("Invalid input -> auth"); groups printed `default v3`, `conftest
  v1`, `conftest2 v2c`, the last two typed the other way round, twice. A
  group of v3 is keyed by its level too: `conftest v3 auth` typed where
  `conftest v3 noauth` is adds a second group, printed after the first,
  `no snmp-server group conftest v3 auth` removes it alone, and `conftest
  v3 noauth` typed again is refused ("Error:  Access Entry already
  exists.") (seen). The grammar sorts groups as the index of the SNMP
  access table does (RFC 3415): a name by its length first, then the
  version and the level by their numbers, a guess that fits; where `priv`
  goes among the levels of one name is not seen. It holds a group of v1 or
  v2c at the level `none`, which no line types or prints, as YANG wants
  every key; whether `no snmp-server group <name> v3` removes the group of
  `noauth` is not known (the grammar types the level). A host is keyed by its
  address and version: `version v2c` typed for an address with a host of
  v1 adds a second host (seen). A line without a version is of v1, its
  removal too: `no snmp-server host <ip>` removes the host of v1, and
  where the address has none answers "error: cannot configure trap host"
  and removes nothing (seen); `no snmp-server host <ip> version v2c`
  removes the host of v2c (seen, typed by hand). The grammar types a host
  of v1 as `version v1` (seen taken) and its removal without (`Implied`);
  whether `no snmp-server host <ip> version v1` is taken is not known. A
  host of v3 is typed with its level and user (`version v3 auth <user>`),
  and removed so, as p.1561 types its removal, untried: no run has made one
  yet, and whether the user must be an SNMP user of the switch is not
  known. `port 80` typed after the community of a host of v1 it held
  without a port was taken and the host printed as before: the model
  ignores a line with a port after a community, which the planner refuses;
  whether a new host takes a port, and one of v3, is not known. A security level for v1 is refused, "Invalid input -> <user>" (seen:
  the level is taken for the community), as for v2c, a guess. Hosts printed by address and version
  whatever the order made: two of v1 typed either way round, one of v1
  typed after one of v2c at the same address; a new one of v1 before the
  host of v3 held at a lower address: the grammar sorts them by address and
  version with those of v3 last (`Grouped`, `Sorted`), which fits the
  manual's listing too; another version at another address is a guess. A
  host of v1 or v2c typed without a community prints with one the switch
  chose, masked (`version v1 .....`, `version v2c .....`), which
  `plan.Verify` takes for the switch's (`Derive`) but a plan types again on
  every run; what it is is not known. A community or a port typed without
  a version is refused ("Invalid input"), and a port after `version v1`
  without a community ("Invalid input -> 80": `port` is the community
  there), so the grammar types them after the version, the port after the
  community or the user (p.1561). A host typed again with another community
  is taken (seen); the grammar has the host line overwrite. A view prints its
  subtree by the name of its longest known prefix (`mib-2` for
  1.3.6.1.2.1, `mgmt.2` for 1.3.6.1.2.2), which the grammar holds and types
  (`mib-2` typed is taken as it is), with two blanks before `included`; a
  name it does not know is refused ("Invalid MIB subtree", `mib-3`), so the
  grammar takes the names of SNMPv2-SMI and the groups of MIB-II only, the
  others taken to print alike. `snmp-server enable vlan` holds one VLAN (seen on the
  ICX6430): 3001 typed over 1 replaced it, 3004 then 3001 left 3001 alone,
  and `no snmp-server enable vlan 3001`, then the line for 1, brought the
  first back. The grammar holds it as one value that overwrites.
  <!-- conformance: snmpv3 -->

### What the switch prints

- Order. Sections and list entries are in the order of the captures, which
  is a guess where they have one entry or none: several VRFs under `router
  bgp`, neighbors with more than `remote-as`, interface kinds other than
  `ethernet` and `ve`. The ICX6430 prints the global lines not
  alphabetically: the VLANs by id, a new one among them; then
  `loop-detection-interval`; `aaa`, `console timeout`, `jumbo`, `enable`,
  `hostname`, `ip arp inspection vlan` and `ip dhcp snooping vlan` (each
  sorted), `ip address`, `ip dns`, `no ip dhcp-client enable`, `ip
  dhcp-server` (`PrintedAfterSibling`: the ICX6610 prints it after `ip
  dhcp-client disable`, before the DNS lines), `ip multicast` with the mode,
  query interval and version before `leave-wait-time` and `age-interval`,
  `ipv6 raguard` (the VLANs sorted), `logging console`, `mac-age`, `no
  telnet server`, the users in the
  order they were made, then `radius-server` and `tacacs-server` lines, `cdp
  run`, `fdp run` and `snmp-server view`, then `snmp-server community`,
  `contact`, the traps, `enable vlan`, `location`, `host`, `group`, `user`,
  `clock`, `ntp`, `web-management`, `banner motd`, then the interfaces, then
  the numbered (sorted), named IPv4 and IPv6 access lists (`PrintedAfter`);
  in a port the lines of flexible authentication (`authentication`,
  `dot1x`), then `port-name`, `loop-detection`, then before `inline power`
  `disable`, `ip access-group`, `ipv6 traffic-filter`, `use-radius-server`,
  `dual-mode`, `dhcp snooping`, `spanning-tree root-protect` and
  `designated-protect`, `arp inspection trust`, `source-guard enable`, after
  it `voice-vlan`, `pvstplus-protect`, `stp-protect`, the limits,
  `stp-bpdu-guard`, `raguard`, `port security`, in which the secure
  addresses in the order made; in a VLAN `spanning-tree`, `spanning-tree
  802-1w`, its priority, the RSTP settings of its ports by port, then
  `webauth`, `management-vlan`, `default-gateway`; in a DHCP pool the lines
  by their words, each seen alone: `bootfile`, `dhcp-default-router`,
  `dns-server`, `domain-name`, `excluded-address`, `lease`,
  `netbios-name-server`, `network`, `next-bootstrap-server` (`deploy` last,
  a guess); in the global `authentication` block `critical-vlan` before
  `auth-default-vlan` (where `restricted-vlan` stands among them is a
  guess). Where the lines of flexible authentication of a port
  stand among each other is a guess. Also seen: `errdisable recovery`
  after the VLANs, `ip arp inspection syslog disable` before `ip address`,
  `logging facility` and `logging host` before `logging console`, `no
  logging on` and `logging cli-command` after it, `ip access-group` in
  before out, the logging hosts, `errdisable recovery` causes, values of
  `pass-through` and levels off `logging buffered` sorted. Where the other
  lines go among these is a guess: among the lines after the users, between
  `loop-detection-interval` and `errdisable`, among the lines of a pool. New
  sections are guessed unless a page is given: the other banners with
  `banner motd`; `spanning-tree single` after `global-stp`; `mstp` after the
  VLANs and `authentication` after `mstp` (upgrade guide p.18) and before
  `system-max`; the other global lines, `port security` among them,
  alphabetical; named access lists after the other `ip` and `ipv6` lines;
  `router ospf`, `router ospf vrf` and their IPv6 forms before the
  interfaces (L3 guide p.575, a listing); `interface management` first and
  `interface tunnel` last (traffic management guide p.56-57), `interface
  loopback` after `interface ve`; `lldp run` at the end. Lines inside a
  block follow the samples where they show an order (`pvstplus-protect`
  after `dual-mode`, L2 guide p.308), and so do options on one line, guessed
  where the manual types them otherwise (`server` of NTP, p.1103).
  <!-- conformance: print-order --> <!-- conformance: section-order -->
- IPv6 addresses are held in RFC 5952 form. The capture has no address with
  a run of zeros, so how the switch abbreviates is unknown.
  <!-- conformance: ipv6-abbreviation -->
- `spanning-tree rstp` is taken as printed; the values of `speed-duplex` are
  those of p.1585, the 10G ones as the ICX6610 prints them (`10G-full`). The
  ICX6430 finds `speed-duplex 1000-full` ambiguous ("Ambiguous input ->
  1000-full", with `1000-full-master` and `-slave`), which the grammar
  refuses. Seen on the ICX6430 and held as printed: the subtree of an SNMP
  view by its name (see SNMPv3), a DHCP pool's network as address and mask,
  a secure address with the VLAN that has the port untagged.
  <!-- conformance: printed-values -->
- Values the manual does not show printed at their default (OSPF cost,
  intervals and priority 1, tunnel MTU 1476, keepalive 10 3, PMTUD on, NTP
  serving) are taken as not printed: a desired default is planned on every
  run. Seen not printed on the ICX6430: the `version 4`, `minpoll 6` and
  `maxpoll 10` of an NTP server or peer (the defaults of p.1103), `raguard host` of a port,
  `maximum-preference high`, `radius-server retransmit 3`, `logging
  buffered debugging` (taken and not printed, so not in the grammar),
  `mac-authentication password-format xxxx.xxxx.xxxx`, `auth-order dot1x
  mac-auth`, globally and on a port, `max-hw-age 70`, `max-sw-age 120`, `ip
  multicast version 2`, the port 514 of a logging host, a port's
  `authentication max-sessions 2` and `reauth-timeout 60` (the defaults of
  p.128 and p.130) and `dot1x port-control force-authorized`, and, on a
  switch image, which runs STP in every VLAN by default (L2 guide p.235), a
  VLAN's `spanning-tree`, which the grammar holds for a router image only.
  Seen filled in where a line leaves them out (`Fills`), which the model
  does, also as it makes a block: a host of `radius-server` with `auth-port
  1645` alone prints `acct-port 1813 default` after it, one of
  `tacacs-server` with `auth-port 4949` alone `default`, and one with the
  default port alone (1812, 49) prints bare; a new DHCP pool gets `lease 1 0
  0` and `network 0.0.0.0 0.0.0.0`, which the switch refuses typed ("Error
  - subnet mask cannot be 255.255.255.255 or 0.0.0.0"); `ip multicast
  query-interval 60` brings `ip multicast age-interval 140`, kept when the
  interval changes. The ICX6430 takes an age interval as the next multiple
  of 20 ("Membership time must be multiple of 20. Changed to 160" for 141
  and 142), which the grammar's type does with a value given; twice the
  interval and 20, rounded so, for another interval is a guess, and a plan
  from the model types the age with the interval. A user's `privilege 0`
  is not printed (seen on the ICX6430), and the grammar holds it as absent
  (`Unprinted`), and so is a VLAN's `auth-mode username-password
  auth-methods radius` of Web Authentication (seen), which the grammar
  holds as absent (`Fills`). What is on by default prints as its `no` line when off:
  `logging on`, the levels of `logging buffered` but debugging, the traps
  of `snmp-server enable traps` but `mac-notification` (p.751, p.740,
  p.1553, p.1556), `filter-strict-security enable` (p.431; seen on the
  ICX6430 as `no filter-strict-security enable`, which finds it incomplete
  without `enable`), and a port's `authentication filter-strict-security
  enable` (p.125), which the ICX6430 takes and does not print, and prints
  as `no authentication filter-strict-security enable` when off (seen).
  <!-- conformance: default-values -->
- Free text (`port-name`, `snmp-server contact` and `location`, access list
  rules, a banner) runs to the end of the line and keeps the blanks between
  its words as typed, and quotes are part of it: seen on the ICX6430 for
  `snmp-server location`, which `no snmp-server location` with the text
  with other blanks removes, and for `port-name`, which prints in quotes
  where typed in quotes (`port-name "Voice-2"`) and without where typed
  without (`port-name e2e-test`, `port-name conformance test port`); `show
  interfaces brief` prints the quotes in its name column too, so the
  switch holds them as part of the name; `show interfaces brief` lists a
  name typed without quotes without them (seen). A tree, its text and its
  JSON (`icxconf`) hold the text the switch holds, quotes included. Over
  gNMI the text of `port-name` (of a port, a VE and a tunnel) and of
  `snmp-server contact` and `location` (`Quoted` in the grammar,
  `icx:quoted` in the module) reads without one pair of double quotes
  around it, `"Voice-2"` and `Voice-2` alike as `Voice-2`; that the switch
  keeps a pair of quotes around a contact and a location as it does around
  a port name is not seen (quotes within a location are). The quoted word of a
  community, access list rules, a banner and the one-word name of a LAG's
  port read as held. The ICX6430 refuses a port
  name of more than 255 characters ("Error - port name exceeded maximum
  255"), and so does the model; that the switch counts them without the
  double quotes around the name is a guess. A banner drops the blanks around a line.
  <!-- conformance: free-text -->
- The ICX6430 prints two blanks in `dual-mode  <vlan>` (so does upgrade
  guide p.20) and `default-gateway  <address> <metric>`, which the grammar
  writes as a gap; such a line is typed with one blank, taken to be the
  same command.
  <!-- conformance: double-blanks -->
- Port lists the manual only types print as the nearest printed kind does:
  with `ethe` for `mstp` (like a VLAN's), with `ethernet` for `disable` in
  a LAG. Seen with `ethe`: `multicast router-port`, `dot1x enable` and
  `mac-authentication enable` (`dot1x enable ethe 1/1/4`; the security
  guide prints one port each, once with `ethernet`, p.262). Several ports on one line where the
  command reference gives one (p.354, p.779) is a guess.
  <!-- conformance: auth-port-lists -->
- The configurations in `fastiron/testdata/manual` are composed from the
  manual samples, not captured. They leave out a bare `vlan 1 name
  DEFAULT-VLAN by port`, which the switch prints but `conf.Config` does not
  (a fixed block without content).
  <!-- conformance: composed-configs -->

### Features from the manuals

A node's evidence (`conf.Evidence`, the `evidence` statement of the YANG
module, `icxconf evidence`) tells whether the capture shows its line, a
manual prints it (samples of older releases and other products, and
flattened listings, included) or a manual only types it.

Port authentication and AAA:

- Only flexible authentication (08.0.20 and later) is in the grammar; the
  upgrade converts the older `dot1x-enable` block and global
  `mac-authentication` lines (upgrade guide p.17). Of the per-port
  `mac-authentication` lines, those the command reference does not mark as
  of the older syntax are in. Seen on the ICX6430, and refused so by the
  model, which the checks meet first: `dot1x enable` and `mac-authentication
  enable` need `auth-default-vlan` ("Error - Auth-Default-vlan-id must be
  configured before enabling MAC-Auth/Dot1x"), which needs the VLAN ("Error
  - Vlan 3001 does not exist"); a restricted or critical VLAN needs a port
  in it, as the security guide asks of an "active" VLAN (p.260; "Error -
  Vlan 3003 does not exist" for one without); `auth-fail-action
  restricted-vlan` needs the restricted VLAN ("Error - Restricted VLAN is
  not configured"); 802.1X or MAC authentication is refused on a port
  untagged in a VLAN other than the default one ("Error - MAC-AUTH/Dot1x
  cannot be enabled on UNTAGGED port 1/1/4 on non-system default vlan", a
  line per port), so the checks take a test port out of such VLANs first;
  every line of a port's `authentication`, `dot1x` and `mac-authentication`
  needs one of them enabled ("Error - Flexauth is not enabled"); `dot1x
  port-control` needs 802.1X on the port and `authentication auth-order`
  either on it. The `authentication` block prints nothing without content
  (`Content`), and where it holds only the `dot1x` and `mac-authentication`
  settings but enable (`max-req`, `max-reauth-req`, the timeouts,
  `dot1x-override`, `password-override`, `password-format`) the ICX6430
  prints them one level deep without the `authentication` line (`Headless`);
  that they print under it with other lines is a guess. A restricted or
  critical VLAN with a tagged port is taken (seen), and so a port's
  `authentication fail-action restricted-vlan` is refused for a VLAN
  without ports ("Error - Incorrect VLAN 3003 specified for port 1/1/4",
  taken to need a port as the global one does). A port's
  `auth-default-vlan` is refused where it is the global one ("Error - Must
  not be same as global auth default Vlan 3001"). A VLAN after
  `timeout-action` is refused but after `critical-vlan` ("Invalid input ->
  3001" after `success`), and `critical-vlan` without one where no global
  critical VLAN is set ("Error - Global Critical VLAN must be configured or
  specify the VLAN"); with a VLAN a port takes it and prints it
  (`authentication timeout-action critical-vlan 3001`, seen, as p.255 types
  it), but the global critical VLAN, which it prints as no VLAN (seen for
  3004), and the model holds so (`Fills`). In two runs, the same way each time, the ICX6430 dropped the global
  `authentication` block where a port with 802.1X held `timeout-action
  critical-vlan 3002`, 3002 the global `auth-default-vlan`, and the way back
  typed `no authentication timeout-action critical-vlan 3002` on the port,
  then `no tagged ethe 1/1/4` in VLAN 3002; which of the two lines did it is
  not known, and the model keeps the block. `dot1x auth-timeout-action <action>` and `mac-authentication
  auth-timeout-action <action>` print as `authentication timeout-action
  <action>`, and `mac-authentication dos-protection` as `authentication
  dos-protection`: the grammar has these lines once, as printed. `dot1x
  auth-filter` is refused for a filter of the global table that is not
  there ("Error - filter 1 is not configured in the global table"); the
  grammar has no such table and refuses every filter. `dot1x
  disable-filter-strict-security` prints as `no authentication
  filter-strict-security enable`, which the grammar has instead. Taken and
  not printed, with flexible authentication, so ignored by the model, which
  the planner refuses: `mac-authentication apply-mac-auth-filter` and
  `mac-authentication enable-dynamic-vlan` (that one also without). `filter-strict-security` alone is "Incomplete
  command." on the ICX6430, globally (`no filter-strict-security`) and on a
  port: `filter-strict-security enable` is the line, printed `no
  filter-strict-security enable` globally when off, and `authentication
  filter-strict-security enable` on a port, which is on by default.
  <!-- conformance: flexible-auth -->
- The ICX6430 prints a port's `authentication ...` and `dot1x ...` lines
  first, before `port-name` (seen for each of them alone), where the
  upgrade guide prints them after the other lines (p.19-21); the grammar
  prints them first, and where they stand among each other, `authentication`
  before `dot1x`, is a guess. It prints `use-radius-server` after
  `loop-detection` and `voice-vlan` after `inline power`.
  <!-- conformance: auth-interface-order -->
- `aaa authorization` and `aaa accounting` hold one line per service, so
  `commands` cannot have two privilege levels. An authentication list is
  `default`, but for `aaa authentication enable implicit-user`, which the
  ICX6430 prints after the default list of `enable` and the grammar holds
  as a list `implicit-user` without methods.
  <!-- conformance: aaa-services -->
- An ICX 6xxx does not run DHCP snooping, ARP inspection and IP source guard
  together with 802.1X or MAC authentication (security guide p.402); the
  planner does not refuse it. The ICX6430 takes `ip dhcp snooping vlan`, `ip
  arp inspection vlan` and `ipv6 raguard vlan` only for a VLAN that is there
  and has ports ("ERROR: vlan 3001 not defined or active", the last with a
  full stop), the model too, and takes such a VLAN with a tagged port (seen
  for each). Web Authentication needs a port in the VLAN as well,
  `spanning-tree` and `loop-detection` in a VLAN without ports are taken and
  ignored (`conf.Ignored`), and `dual-mode` needs the port tagged in a VLAN
  ("error - cannot set untagged port 1/1/4 to dual mode"). `multicast
  router-port` of a port the VLAN does not hold is taken and dropped with
  "Warning! multicast router-port ethe 1/1/4 are not in VL3001, removed";
  what it does where the VLAN holds some of the ports is not known (the
  model drops the line). Optical monitoring is refused on a copper port
  ("Port 1/1/4 is 1G Copper and cannot support Optical Monitoring
  feature."): the model admits it on a port of a module whose type names
  fiber or SFP. A line the switch takes and ignores is refused by the
  planner, which no line leads to the desired state. A secure address of a
  VLAN that does not hold the port is refused ("Port 1/1/4 is not a member
  of VLAN 3001", "Error - Could not add Secure MAC to port 1/1/4"), and one
  without a VLAN on a port tagged in a VLAN and untagged in no other but the
  default one ("Valid VLAN ID must be present for tagged port.").
  <!-- conformance: dhcp-snooping -->
- Only a bare `radius-server host <ip>` is printed, by release 04.0.00
  (security guide p.200). The ICX6430 takes each option only after the one
  before it (`auth-port`, `acct-port`, the usage, `key`, then `dot1x` and
  `port-only`; p.1041), as for `tacacs-server host`; the grammar nests them
  so. It refuses `port-only` after the key ("Invalid input -> port-only")
  and an accounting port of a TACACS+ host ("Invalid input -> acct-port 4950
  default"), which the grammar leaves out. A host line typed again replaces
  the options of either (seen), but for the key, of a RADIUS host and of a
  TACACS+ one, which stays where the line leaves it out (seen; `Stays`: a
  plan removes the host to take the key away); it prints `dot1x` after the
  key (seen). What
  it fills in is under the default values.
  <!-- conformance: radius-host -->

OSPF:

- The command reference has no OSPF commands; they are from the L3 guide
  (p.231-317). `router ospf` with its areas is printed only by an RX router
  (L3 guide p.284) and in flattened listings (p.575-576); its other lines,
  `router ospf vrf` and the OSPFv3 lines are typed only.
  <!-- conformance: ospf-source -->
- An area is kept as written: `0` and `0.0.0.0` are different values. `area
  <id> stub <cost>` and `nssa` are taken to print on the area's own line;
  changing them removes the area first, which the switch may refuse while
  interfaces are in it.
  <!-- conformance: ospf-area -->
- `ip ospf area` is taken to need the area in `router ospf`, hence the
  order.
  <!-- conformance: ospf-area-order -->
- The mode of `router ospf vrf <name>` is `config-ospf-router-vrf-<name>`
  (L3 guide p.237) or `config-ospf-router` (p.266), so its step only says
  that the prompt changes. `graceful-restart` is on by default in a VRF
  (p.266), not said to be for the default VRF (p.265); both are taken to
  print it when typed.
  <!-- conformance: ospf-vrf -->
- `ip ospf md5-authentication key-id <n> key <key>` is from the description
  of the parameters (L3 guide p.238-239); the line printed there, `ip ospf 1
  md-5-authentication key-id 5 key 2 $on-o` (p.239), is taken for a
  misprint.
  <!-- conformance: ospf-md5 -->

Interfaces and tunnels:

- No manual prints a GRE tunnel: `tunnel mode gre ip`, `keepalive`, `ip
  mtu`, `tunnel loopback`, `tunnel path-mtu-discovery disable` and the
  tunnel's `ip address` are typed only, and the block is shaped like the
  printed IPv6 tunnel (admin guide p.147). `tunnel source` prints `loopback
  1` there; the ethernet and address forms are guesses. A static route
  through a tunnel is `ip route <prefix> tunnel <n>` (L3 guide p.113);
  another kind of interface as next hop is a guess.
  <!-- conformance: gre-tunnel -->
- `interface management` prints `no ip dhcp-client enable` on an ICX 7750
  and nothing on an ICX 6650 with a static address (traffic management
  guide p.56-57); the DHCP client is taken to be on by default, as the
  ICX6430 switch image prints the global `no ip dhcp-client enable`. The
  ICX6430 lists a port `mgmt1` in `show interfaces brief` but prints no
  `interface management`.
  <!-- conformance: management-dhcp -->
- `bandwidth` prints after the IPv4 lines of a virtual interface (p.1473)
  but first on an ethernet one (p.1471); the grammar prints it after the
  IPv4 lines on both. The ICX6430 switch image knows neither `bandwidth`
  nor `ipv6 enable` on a port, which the grammar marks for a router image.
  <!-- conformance: bandwidth-order -->
- `ip helper-address` is typed only; one list per direction of `ip
  access-group` and `ipv6 traffic-filter`, which the ICX6430 prints in
  before out.
  <!-- conformance: access-group -->
- `broadcast limit` prints a bare rate (traffic management guide p.56; the
  ICX6430 prints `broadcast limit 8192`) where the command reference types
  `kbps` after it (p.183), which the ICX6430 refuses ("Invalid input ->
  kbps"): the grammar has no `kbps`. Its threshold and port-shutdown options
  are left out. On an FCX, ICX6430, ICX6450, ICX6610 and ICX6650 `multicast
  limit` and `unknown-unicast limit` have no rate and count that traffic in
  the port's broadcast limit (traffic management guide p.54); the ICX6430
  refuses a rate after them ("Invalid input -> 3000"). It prints
  `unknown-unicast limit ` with a blank after it, which the renderer leaves
  out, and notes for `no broadcast limit` that the other lines stop counting
  (`Note - "unknown-unicast limit" will not take effect with this command
  disabled.`, twice for one such line). The guide gives the ICX6430 a packet
  rate in steps of 65536 that a rate is rounded up to, yet it prints 8192,
  so its unit is unknown. The ICX6430 on 08.0.30u takes 8192 and 16384 as
  typed and rounds `broadcast limit 10000` up to 16384 with `Note -
  Broadcast Limit value is being rounded up to 16384 on port 1/1/1.` (seen),
  which the grammar takes for a note. The model takes any rate, so a rate
  the switch rounds reads back as the rounded one; the fake switch keeps the
  rate as typed. Whether it steps in multiples of 8192 or in powers of two is
  not seen.
  <!-- conformance: traffic-limits -->
- A VLAN's `multicast active`, `multicast passive` and `multicast
  disable-multicast-snoop` are typed from the command reference only. How the
  ICX6430 combines them with the global `ip multicast` mode, and whether a
  VLAN snoops with no global mode set, is not seen.
  <!-- conformance: vlan-snooping-mode -->
- `inline power` without options is seen on the ICX6430 on the three ports
  `show inline power` tells Admin On, and none on the one it tells Off;
  its options are typed only (p.467). Whether a port of a model with PoE on
  by default prints it is unknown.
  <!-- conformance: inline-power -->

Access lists:

- Numbered lists print one line per rule (security guide p.131), sorted by
  number on the ICX6430, IPv6 lists as a block (p.169), and so do named IPv4
  lists on the ICX6430, all after the interfaces; it prints no named IPv4
  list without a rule (`Content`), yet holds it: a list of that name and the
  other type is refused ("A named standard access list with this name
  already exists."), the model too, and a plan, which works from what the
  switch prints, does not remove it (see the next item). It refuses a rule
  of an extended list in a standard one, numbered or named (`access-list 51
  permit ip any any`: "Invalid input -> any any"), which the model does. No
  block has an exit line.
  <!-- conformance: acl-print -->
- A block the switch prints only with content may be held empty, and then
  nothing it prints shows it, nor the configuration the gateway and the
  suite read: seen for a named IPv4 access list, left by a run whose rule
  the switch refused; taken to hold as well for the global
  `authentication` block and a port's `port security`, the other blocks
  marked `Content`. `conf.Opened` finds the blocks of such nodes that config
  lines entered or made. The suite types the removal of each (`no ip
  access-list <type> <name>`, `no authentication`, `no port security` in the
  port) after every check that opened it, whatever the switch prints, and
  takes a refusal of one it does not hold for no error: the ICX6430 took
  `no ip access-list extended <name>` for a list it no longer held without
  a word once, and answered ` ACl conftest-ext2 is not present` another
  time. At the end of the run `read/residue` reads the access lists with
  `show access-list all` (p.1133), as lines starting "Standard IP access
  list <name>" or "Extended IP access list <name>" (p.1134 prints a numbered
  one so; a named one is taken to print alike, which `sim` does), and lists
  any the starting configuration does not print; the ICX6430 printed
  nothing where it held no list, and output naming no list it reads makes
  the check differ. No show command is known for the other
  blocks. After a failed Set, `device` types the removal of each block the
  plan opened and the configuration before lacks, once the switch prints
  that configuration again. A line the switch takes and does not print
  (`conf.Ignored`) may also be held unseen; the planner refuses such
  lines, and the suite does not remove them, as for most of them a removal
  is a change of a default.
  <!-- conformance: unseen-blocks -->
- A rule is kept as text, checked for its first word only. If the switch
  prints a rule otherwise than it was typed (a prefix for a wildcard mask,
  say), every plan types it again.
  <!-- conformance: acl-rule-text -->
- A rule goes in only at the end of a list: a plan removes every rule after
  the first difference and types them again, which leaves a list in use
  short in between. Sequence numbers are not modelled, and two equal lines
  in one list are refused.
  <!-- conformance: acl-order -->

Layer 2:

- Of the spanning tree lines `spanning-tree 802-1w` and `priority` in a
  VLAN, the port protections and `errdisable recovery` are seen on the
  ICX6430; `spanning-tree single`, MSTP are typed only. The ICX6430 takes
  `spanning-tree 802-1w priority` and prints nothing in a VLAN without
  `spanning-tree 802-1w`, and in one with it but without ports (seen), which
  the model takes for a line it ignores there; in a VLAN with both it
  prints it after `spanning-tree 802-1w` and takes a new one over the old
  (seen). The RSTP settings of a port in a VLAN print as one line per
  port, the ports sorted: `spanning-tree 802-1w ethe 1/1/4 path-cost 20000
  admin-edge-port`, `... priority 64 admin-edge-port` (seen), with `ethe`,
  which the grammar types too; the ICX6430 finds the port alone incomplete,
  and refuses them in a VLAN without 802.1W ("Error - IEEE 802-1w is not
  enabled"). Typed one setting at a time (seen): `path-cost` or `priority`
  adds it to the line, `admin-pt2pt-mac` replaced `admin-edge-port`, and
  `admin-edge-port` alone left `path-cost` and `priority`, and the line with
  both flags printed `admin-pt2pt-mac` alone (an interface takes one of
  them, p.1576): the model keeps `admin-pt2pt-mac` of the two (`Fills`).
  The grammar holds one entry per port and types its whole line
  (p.1578 types the options in one line), which overwrites but
  `path-cost` and `priority` (`Stays`); a line with `path-cost` or
  `priority` alone, which keeps the flags, is not typed. Where `path-cost`
  and `priority` stand to each other, whether both flags stand in one line,
  and how `no` with the whole line takes the entry away are guesses; the
  priority is a multiple of 16 (p.1578). `no spanning-tree designated-protect` prints `STP: VLAN 5
  Designated-protect port 1/1/4, inconsistent state removed`. A VLAN knows
  no `loop-detection shutdown-disable` ("Invalid input ->
  shutdown-disable"), a port does.
  <!-- conformance: stp-print -->
- Port security on a port is a block whose lines the ICX6430 prints one
  level deeper than the interface's, and does not print without them
  (`Content`); its prompt names the port and its speed
  (`config-port-security-e1000-1/1/4`). A secure address typed without a
  VLAN, or with the VLAN that has the port untagged, prints with that VLAN
  (`secure-mac-address 0000.5e00.5301 5`), which the model fills in (where
  the port is in the default VLAN only, what it prints is not known); one of
  a VLAN that does not hold the port is refused, and one past the maximum,
  1 by default ("Error - Could not add Secure MAC to port 1/1/4"). One
  without a VLAN on a tagged port is refused (see DHCP snooping), so its
  check cannot add the VLAN to it; whether a VLAN that holds the port
  tagged is taken is not known. The guide prints
  a secure address of a tagged port with its VLAN twice
  (`secure-mac-address 0000.0011.2222 10 10`, security guide p.192), which
  the grammar does not read. `violation restrict` prints as typed, with its
  minutes after it when given (`violation restrict 10`), and a new number
  of minutes over the old is taken; the age of `violation restrict` is 5
  minutes by default (p.1708), and whether 5 prints, and how the action
  changes to `shutdown`, is not known.
  <!-- conformance: port-security -->
- IPv6 RA guard: the ICX6430 prints `ipv6 raguard policy <name>` with no
  lines below it, `ipv6 raguard vlan <id> policy <name>` and a port's
  `raguard trust`, and `logging` of a policy one level deeper; the other
  lines of a policy (p.739, p.828) are typed only. It refuses `prefix-list`
  in a policy ("Invalid input -> prefix-list conftest"); the line names an
  `ipv6 prefix-list` (p.985), which the grammar lacks, so it is marked for a
  router image. It refuses the policy of a VLAN that is not there ("ERROR:
  RA-guard policy conftest not found.") and a VLAN without ports, and prints
  the VLANs sorted.
  <!-- conformance: raguard -->
- Web Authentication of a VLAN is printed as `webauth` with `auth-mode
  username-password auth-methods local` one level deeper by the ICX6430,
  which refuses it in a VLAN without ports ("error - failed to create
  webauth vlan because ports were not configured in L2 vlan 3001");
  `enable` is printed one level deeper too; its other lines (captive
  portal, passcodes, web pages, timers) are left out. The prompt names the
  VLAN (`config-vlan-3001-webauth`, seen). `auth-mode username-password`
  without methods is taken and prints nothing, and so is `auth-methods
  radius`, the default; the grammar has the line with its methods only,
  and holds RADIUS alone as absent.
  <!-- conformance: webauth -->
- A DHCP server pool's mode is `config-dhcp-<name>` (L3 guide p.87, seen on
  the ICX6430); its addresses are typed after commas (L3 guide p.90) and
  after blanks (p.87), and the grammar takes blanks. The ICX6430 prints the
  network as address and mask, where the guide types a prefix length (p.91),
  and the grammar types it so too, taken to be taken as typed: the switch
  refused only the mask 0.0.0.0 it gives a new pool, and refuses `deploy`
  with that network ("Error - Bad address pool subnet network and mask").
  A plan does not type the lease and network the switch gives a new pool
  (`Fills`), and types `deploy` last. How a deployed pool prints is not
  known.
  <!-- conformance: dhcp-pool -->

Management:

- `clock timezone` is printed by an RX router only (L3 guide p.284) and by
  the ICX6430; `ip dns domain-list` (L3 guide p.44) and `ip default-gateway`
  (admin guide p.57) by a switch image; the ICX6430 prints `clock
  summer-time`, `logging console`, `logging persistence`, `jumbo`,
  `web-management https` and `no web-management http`, `ntp` with `disable
  serve`, its `disable`, `authenticate`, keys, `master`, servers and peers
  with `key` and `burst`, `ip multicast active` and `leave-wait-time`, and its management
  gateway as `default-gateway` of the management VLAN rather than `ip
  default-gateway`, and took and printed `snmp-server location`, `contact`
  and its traps, `radius-server key` and `retransmit`, `tacacs-server key`,
  `console timeout`, `loop-detection-interval`, `cdp run`, `fdp run` and
  `banner motd`, and took `telnet server`, `web-management http` and
  `https` and the removal of each as modelled. It takes `mac-age-time` 0 or 10 to 570 seconds ("Error -
  600 not equal to 0 or between 10 and 570") and prints `mac-age-time 500`
  as `mac-age 500`, takes `mac-age 500` typed (seen), which the grammar
  types, and a new age over the old; `no mac-age 500` removes it. It takes `snmp-server enable
  traps mac-notification` and prints nothing (a line the model ignores), and
  does not know `ip radius`, `ip syslog` and `ip tacacs source-interface`,
  `snmp-server trap-source` and `hitless-failover enable` ("Invalid input"),
  which the grammar marks for a router image, a guess, nor NTP
  `source-interface` ("Invalid input -> source-interface ethernet 1/1/4"),
  which the grammar marks so too. It refuses NTP `access-control vlan` for
  a VLAN without ports ("Error: VLAN id 3001 is not configured."); that a
  VLAN with ports is taken is a guess. The other management
  lines (`logging` but those above, `ip ssh`, the other `snmp-server` lines,
  `management-vrf`) are typed only. In `ntp`, `no disable serve` removes
  `disable serve` and `no disable` removes `disable` (seen); what each does
  to the other line is not known, and a plan types neither so.
  <!-- conformance: management-lines -->
- A new `management-vrf` needs the old one removed first (p.816).
  <!-- conformance: management-vrf -->
- A banner of several lines is typed after `banner <kind> <delimiter>`,
  which the ICX6430 answers with the line "Enter TEXT message, End with the
  character '$'." (admin guide p.82), then echoes each line of the text
  without a prompt until the line that ends with the delimiter. For the
  lines `conformance banner`, an empty one and ` of three lines$` it prints,
  after `web-management`, `banner motd $`, `conformance banner`, `$`, `of
  three lines$`: the delimiter typed, each line without its leading blanks,
  an empty line as the delimiter alone, the delimiter at the end of the last
  line. `no banner motd` removes it, and an SSH login does not show it. The
  delimiter alone on the last line leaves an empty last line, which it
  prints as the delimiter alone; `banner motd $conformance one line$` is
  refused ("Invalid input -> one line$"), so a text with a blank is typed
  line by line; a line's leading blanks go (all seen). The grammar holds a
  text without the blanks around its lines and without an empty first line,
  prints it so with the first delimiter it lacks, and reads the delimiter
  alone as an empty line, but before `!`, `end` or nothing, where it ends
  the text. A text of one word between two delimiters on its line (`banner
  exec $conftest-exec$`, p.163) the ICX6430 answers like the line that opens
  a text, and waits for its lines, so a text of one line is typed as one of
  several too; how the text on the opening line counts is not known (the
  model drops it). Not known: whether the switch drops the leading blanks of
  a line when it takes it or only when it prints it. Untried: a line of
  blanks alone, blanks at the end of a line, and whether the switch reads
  its own print back when it boots, where the delimiter alone would end the
  text early. Text after the delimiter on the opening line is not typed.
  <!-- conformance: banner -->

## Limits

- The model refuses the VLANs FastIron reserves: 4087, 4090 and 4093 for
  internal use, 4091 and 4092 unless `reserved-vlan-map` moves them, and
  4094 for single STP (L2 guides 08.0.30d to 08.0.92). The ICX6430 on
  08.0.30u refused `vlan 4094` with "Error - L2 VLAN 4094 is currently
  reserved for single stp vlan Please use a different VLAN ID", and `show
  reserved-vlan-map` listed 4091 and 4092 (seen). The other VLANs are refused
  in the same words, a guess. The grammar has no `reserved-vlan-map`, so
  4091 and 4092 stay refused even where a switch moved them.
- A value a client states, and a list key in a path, holds printable ASCII
  without `?`: the line editor acts on control characters (Ctrl+U erases
  the line typed, so a value could type a command of its own) and, it is
  taken, on `?`, which asks for help. Text of several
  lines (a banner) also takes line breaks and `?`; whether the switch takes
  `?` there is not known. Whether it takes letters outside ASCII is not
  known either. A command the session types holds no control character.
  A value that is no free text holds no blank and is not empty, and a key
  or password is not one digit alone, which reads as the encryption digit
  of what follows. A key of state data is named as the switch prints it.
- A hostname holds none of `#`, `>`, `(` and `)`: the session reads the mode
  from the prompt after the hostname, and loses the switch with such a name.
- Connecting over SSH and opening the shell takes 30 seconds at most.
- Over the serial console (`icx-apply -serial`), a configuration whose text
  holds `SYSLOG: <`, the mark of a log message, fails every read of it, and
  a banner line that begins so is read without it.
- A line without a command in the grammar is reported by `conf.Parse` and is
  not part of the tree, so rendering the tree loses it. The planner neither
  removes nor keeps such configuration: it goes with a block the plan
  removes. `device` logs each such line once and counts those of the last
  read (`Unparsed`); `sim` with a grammar drops them, so that a gNMI Set
  leaves them on the switch is not tested.
- Over gNMI a text marked `Quoted` (`port-name`, `snmp-server contact` and
  `location`) reads without the pair of double quotes the switch holds
  around it. A Set of the text as read types nothing, so the switch keeps
  its quotes, and no Set takes them away or adds them but one of another
  text, typed without quotes, and back. A client cannot ask for a text that
  itself begins and ends with a double quote: the Set is refused
  (`InvalidArgument`), unless it is the text as read (the switch holds
  `""x""`). Quotes are read away only where what stands between them is a
  text the leaf takes: `""` and `" x "` read as held. A subscription on
  change sends nothing where the switch gains or loses the quotes alone,
  and two ports whose names differ in them only read alike. The text is
  split at its first and last character, not parsed: `"a" and "b"` reads
  as `a" and "b`; whether the switch takes such a line is not known.
- The gateway reads the kind of image from `show version` on each new
  session and refuses a Set (`InvalidArgument`) that sets a node the grammar
  marks for the other kind and the switch does not hold already; where the
  label does not tell, every node is taken to be there. The marks are
  guesses beyond what the captures show (see the conformance suite), so a
  Set may be refused for a command the switch has, or pass for one it lacks.
- The planner checks no reference but the VLANs of a port: a desired tree
  that names a VRF, a VLAN or a port that does not exist gives a plan the
  switch rejects part-way.
- The switch prints a secret masked, or encrypted after a digit. A desired
  key that is the one the switch prints as far as its encryption is known
  (`conf.SameSecret`: either encrypted form, or clear text of the measured
  characters) is not typed; another desired secret is planned on every
  run, since the planner cannot tell that the switch has it already, and
  `plan.Verify` does not compare secrets: such a key given in clear text is
  typed again by every Set, which changes nothing on the switch. A client
  that wants no such line gives the encrypted value the switch prints,
  which is typed back as it is. A secret a failed Set set stays.
- Logs, errors and statuses name a line that holds a secret by a label,
  mask the secrets in its output, and do not quote a secret value that does
  not decode; transcripts mask the values. A secret that keys a list entry
  (an SNMP community typed in clear) is part of the entry's path, and
  stands wherever the path is named.
- `conf.Render` writes the text the switch prints, starting with its `ver`
  line; `plan.Script` and `icxconf script` give the lines for a switch
  without configuration. The script leaves out read-only values, and with
  them the `module` lines, so a missing stack unit cannot be provisioned; it
  writes `stack unit` lines for units that may not have joined yet. A
  capture is no script as it is: its secrets are masks, which the planner
  refuses.
- The grammar covers the commands of the capture and part of the manuals
  (`icxconf evidence`). `icxconf uncovered <commands.jsonl>` lists, by
  feature, the configuration commands of an inventory extracted from the
  command reference that no command of the grammar starts with; OSPF, GRE,
  DHCP snooping and port security come from the guides. Left out besides:
  `sntp` (on by default, replaced by `ntp`, admin guide p.41, with no
  commands in an 08.0.30 manual), `ntp-interface`, SNMPv3 keys in clear text and
  views of IPv6 access lists, the
  `dot1x-enable` syntax before 08.0.20, `ip access-group` for some ports of
  a virtual interface, access list names with blanks, MACsec, VRRP,
  PIM, RIP, BGP beyond the capture's lines.
- sFlow and local Ethernet mirroring are manual syntax, not captures
  (admin guide pp.249–257, L2 guide pp.231–234). Only IPv4 collectors,
  one per address, default VRF; `agent-ip` requires v5. No checks of
  source address availability, LAG membership or hardware sampling rates.
  Without port regions the model admits one mirror destination and no
  concurrent monitoring and sFlow forwarding. Detach monitors before
  changing a destination. No VLAN, ACL or individual LAG mirroring.
- A plan is not a transaction. A rejected line stops the run with the lines
  before it applied, and a change that removes before it adds (an address,
  a route distance, a LAG id) leaves a gap between the two. A gNMI Set is
  atomic as far as a way back reaches: after a rejected line, a line without
  an answer, or a result the switch does not hold, `device` plans from what
  the switch then holds back to the configuration before the Set and types
  that. The status says which line failed, what the switch printed, and
  whether the switch is back (`Aborted`) or where it differs (`Internal`).
  Until the switch is read back, other sessions see the partial change.
- The state tree (`icx-gnmi-state`, `/gateway`) lists as waiting for a
  reload the settings below a `Reload` node (`system-max`, stacking) that
  differ from the boot configuration, taken to be the saved one when the
  gateway first reads it and after it sees a restart: a setting saved but
  not reloaded passes for one in effect, and on a switch that prints no
  uptime the list stays until the settings are set back. The saved
  configuration and the scheduled reload are read with every read of `Run`,
  and published with the configuration, the uptime per new session, so
  `saved/differs` lags a `write memory` by others. A reload through the
  gateway is gNOI Reboot; gNMI has none.
- A reload `show reload` tells of holds every Set back
  (`FailedPrecondition`), as does a guard reload (`reload-guard`) a failed
  change left pending, until the switch no longer tells of it, which a
  refused Set asks again, or its time and a minute have passed; this covers
  a reload scheduled by an earlier run of the gateway or by others, which
  with `reload-guard` each Set that types lines asks for after its plan,
  so that the guard neither replaces nor cancels one. A gateway stopped
  during a Set leaves its guard scheduled, which the next run reports as
  `scheduled`: no client can cancel it through gNMI. Whoever decides that
  the running configuration is the one wanted calls CancelReboot of gNOI
  System (`admin`) or types `reload cancel` on the switch, as the
  refusal says. The guard is read back with `show reload` after
  `reload after` and after `reload cancel`: a Set the switch shows no guard
  for types no line, and a cancel after which it still shows one leaves the
  guard pending. Where
  `show reload` prints what the session cannot read, a pending guard is
  known within one run only, and after a restart without the guard `write
  memory` may run while a guard of the earlier run is pending. The guard has
  to cover the whole Set, roll-back included, or the switch reboots in the
  middle of it. With `save=false` the saved configuration may be older
  than the running one, and a guard that runs discards every unsaved change,
  which the gateway logs when it schedules one, once until the saved
  configuration is the running one again. `save` has no default; the
  gateway logs at start which it is, and `/gateway/saved/save` tells it.
  On the ICX6430 a Set of one line takes 0.99 s (median of 50, 0.96 to
  1.03 s), 12 commands: two reads of `show running-config` (0.33 s each,
  for 230 lines), `configure terminal` and `end` (0.10 s each), the line
  and the reload commands around it (0.01 s each). By default the switch
  closes no idle SSH session (`ip ssh idle-time` 0, p.576). A session the switch closed is dialled again at
  its next use, as `sim` with `IdleTimeout` shows; one whose connection is
  dropped without a word costs a command timeout first.
- `-syslog-listen` reads the switch again on a UDP syslog message from it
  (`syslog-sender`, else the addresses of `switch`) that holds
  `running-config was changed` or `startup-config was changed`, in any case.
  The manuals print "running-config was changed from console" (security
  guide p.211, a log buffer line), "startup-config was changed [by <user>]"
  (admin guide p.95, p.292) and the traps "Running-config was changed from
  telnet." and "Startup-config was changed from console." (MIB reference
  p.717); the framing of a datagram, the word after "from" for SSH, and
  whether a change over SSH is logged per line, per session or at all are
  unknown. The switch needs `logging host` with the gateway's address. A
  lost datagram, or no listener, leaves a change by others to the next read
  (`reread`) or Set; the gateway's own change and `write memory` cost a
  redundant read each when their message arrives after the read-back
  started. No SNMP trap is received.
  <!-- conformance: syslog-text -->
- While the switch cannot be read, the last configuration read is served for
  three intervals of `reread`, then withdrawn (`Unavailable`); at once when
  it was marked stale or a change left the switch in an unknown state. A
  `Session` refuses every call after a timeout, a cancellation or a reply it
  cannot follow; whether the switch ran the line is unknown. A Set cut off
  by a stop of `icx-gnmi` runs to its end, rollback included; the stop
  waits for it.
- A gNMI replace that leaves out a block the switch always has (`Fixed`)
  removes the block's content, not the block; one that leaves out a
  read-only value keeps it, and one that gives another is refused.
  `union_replace` is not supported.
- `sim` applies config lines only with a grammar, by the rules of
  `conf.Config`: a plan that passes on `sim` has its order, modes and
  bookkeeping right, not the switch's behaviour. Without a grammar it takes
  no text of several lines. Its scheduled reload runs only when a test calls
  `Fire`, and reverts to what `write memory` saved and restarts its uptime
  without a boot delay. It checks no reference but the VLANs of a port,
  sends no syslog messages, prints entries in the order they were made
  where the switch sorts a list the grammar does not mark `Sorted`, prints a
  `!` after each section where the switch prints its own run of them, and
  prints notes only with `Notes` set, but for the request for a text of
  several lines, which it always prints. A login over the network starts
  in privileged EXEC where the configuration holds `aaa authentication
  login privilege-mode`, as on the ICX6430.
- One program holds a serial device at a time (a lock on it, and the
  terminal's exclusive mode), and a console has one session: the checks
  that need a second are not run over it, and `icx-gnmi` takes no
  `-serial`. Serial devices are opened on macOS and Linux only.
- `icx-apply` replaces the configuration: what the switch holds beyond the
  one wanted is removed, lines the grammar does not know stay (it lists
  them), and read-only values of the file are ignored. It has no reload
  guard and takes nothing back: a line the switch refuses, or a
  difference at the read-back, stops it with the lines before typed and
  nothing saved. A secret the file holds in clear is typed on every run,
  since the switch shows none to compare; a file with the masks the switch
  prints is refused where the switch holds no secret. With `-reload=true`
  the `write memory` before the reload saves the running configuration as
  it then is, the old one with the reload-only settings changed. Over SSH
  a configuration that changes how the session reaches the switch cuts
  the session it runs in.
- Set takes no wildcards (`*`, `...`, `*` as a key value, a list entry
  without its keys inside a path): `InvalidArgument`, also for a delete,
  which the gNMI specification (3.4.6) wants expanded. A delete names what
  it removes in full; a list without keys at the end of a path is the
  whole list for delete, update and replace.
- Wildcards of Get and Subscribe name the outermost nodes they match, a list
  entry by entry, each sent as one value: `/a/...` is `/a`, and a node below
  one that is named is not sent again. A list without keys at the end of a
  path that has no wildcard and no other entry without keys stays the whole
  list, as one JSON array, where the gNMI specification reads it as every
  entry; `[key=*]` asks for the entries. A wildcard path that names no data
  answers without updates; one that fits no node of a model in the origin,
  type and models asked for is `NotFound`. `*` and `...` take no keys, a key
  value that is the text `*` cannot be asked for, and a path with wildcards
  has at most 63 elements. A prefix that names more than one node is not
  sent back: the notifications carry a prefix without elements and whole
  paths. A change to a node above several subscriptions on change is sent
  once, by the first; deletes of what two wildcards name below a deleted
  node are sent for each.
- Get and Subscribe encode values as JSON, JSON_IETF or PROTO. JSON and
  JSON_IETF are the JSON of YANG (RFC 7951) in both: a `counter64` and a
  `uint64` are strings, also in plain JSON, where ygot and some vendors
  write numbers. PROTO is one update per leaf with a scalar: `uint_val` for
  every unsigned integer and counter, `double_val` for a decimal,
  `bool_val` for a boolean and for a set flag (`type empty`), `leaflist_val`,
  `string_val` for the rest, enumerations and unions included. A container
  without a leaf below it (`inline-power` of a port) has no update in
  PROTO: a Get of it alone is `NotFound`, and a subscriber does not see it
  come or go. Set takes JSON, JSON_IETF, string, integer and bool scalars,
  and arrays of them, for leaves; no bytes, ASCII, float or double values.
  A flag is set with `[null]`, a true `bool_val` or, at its own path, the
  JSON `true`; inside an object only with `[null]`. The configuration is
  CONFIG data with no applied state: Get of STATE or OPERATIONAL data
  serves the state tree only.
- With JSON and JSON_IETF, Subscribe sends the whole value at a path, or at
  each node a wildcard path names, for the initial data, a poll, a SAMPLE
  and an ON_CHANGE heartbeat, not one update per leaf, and
  `suppress_redundant` compares that whole value; with PROTO all of these
  are per leaf, and a SAMPLE deletes each leaf it sent that is gone. Changes
  are sent per leaf, those of one change of the configuration and of the
  state told from it in one notification of one time. A sample or heartbeat
  of several subscriptions due together is one notification with the time
  of the newest data among them.
  Sample and heartbeat intervals are a second at the least, which is also
  the sample interval of a subscription that gives none; a shorter one is
  `InvalidArgument`.
- A subscription that names an area before its first read returns
  `Unavailable`; retry it. A root subscription needs the configuration
  first but can start without the areas of state.
- A model whose data is withdrawn tells a STREAM subscription on change
  nothing: no deletes are sent, and when data comes again the stream sends
  what differs from what it sent last. A sample sends nothing meanwhile.
- The order of list entries is the switch's. The planner makes new entries
  in the desired order and never reorders; `plan.Verify` ignores the order
  of entries and of values held as a set (port lists, one line per value),
  and `conf.Diff` does not report it, though the YANG lists are `ordered-by
  user`. The order of values on one line (name servers, authentication
  methods) and of access list rules (`Ordered`) is a value and is planned.
- A configuration file served from disk (`gnmi.FileSource`) is read when
  its time or size changes, also while a writer that writes it in place is
  part-way: what it read stands until the next change. A writer replaces
  the file whole (a rename).

## Operational state

The areas of `state/`, each a module `icx-<area>-oper`, read with show
commands over a CLI session of their own. The parsers were written for,
and are tested on, what an ICX6430-C12 (switch image 08.0.30u, one unit)
and a two-unit ICX6610-48 stack (router image 08.0.30u, three LAGs, a VRF
with BGP for IPv4 and IPv6) printed.

### Seen in the captures

- `show interfaces brief`, `show interfaces`, `show lag brief` (the
  ICX6430 with "No LAG available."), `show mac-address`, `show chassis`,
  `show memory`, `show cpu`, `show media`, on both switches; `show stack`,
  `show version`, `show vrf` and `show lldp neighbors detail` with
  neighbours on the stack only (the ICX6430 answers `show stack` with
  "Invalid input" and LLDP with "LLDP is not running"; its `show version`
  is in the tests of `internal/conformance`, not in those of `state/`).
- `show inline power` of the ICX6430-C12, four PoE ports of one unit. The
  ICX6610-48 without PoE prints nothing.
- BGP: `show ip bgp [vrf X] summary` and `neighbors`, and the same of
  `show ipv6 bgp`, with sessions in the states ESTABLISHED and CONNECT
  only; the default instance without neighbours; a VRF without a route
  distinguisher ("Error - VRF(...) does not exist ..."); the switch image
  ("Invalid input").
- OSPF: only the refusals, "Error: OSPF not running in routing instance
  ..." of the router image and "Invalid input" of the switch image.
- VLANs: `show vlan` of both, with untagged, tagged and dual-mode ports,
  and the ports of one module over several lines; no uplink or MAC-VLAN
  port, no monitoring.
- Spanning tree: `show span` with an 802.1D instance (ICX6430) and three
  of the draft of 802.1W (`spanning-tree rstp`, the stack), `show 802-1w`
  with eight instances (ICX6430), one of them with another bridge as
  root. The switch was the root everywhere else, and no port was
  blocking, alternate or backup.
- Neighbours: `show arp` of the router image (default instance and VRF,
  entries on a LAG as `1/3/4*2/3/5`) and of the switch image (with the
  VLAN); `show ipv6 neighbor` of both, in the states STALE, DELAY and
  REACH, the default instance of the stack empty.
- Routes: `show ip route summary` and `show ip route` of the default
  instance (static and connected), `show ip route vrf X` (eBGP,
  connected, a static route that drops), `show ipv6 route vrf X` (eBGP
  and connected, every route over two or three lines), `show ipv6 route`
  without routes, and the numbers of routes in `show vrf`. The switch
  image answers `show ip route` with "Invalid input".
- Hardware: `show stack stack-ports`, `show license` (stack only; the
  ICX6430 knows neither), `show flash` and `show boot-preference` of
  both, the latter with "Use Default".
- System: `show ntp associations` with synced and candidate servers that
  are configured, `show who` with consoles and one inbound SSH session.
- `show ip multicast group` with groups of IGMP snooping in five VLANs,
  and `show loop-detection status` with loop detection on ports (ICX6430);
  the stack runs neither and says so in one line.

### Guessed

- The table of `show ip ospf neighbor` is that of the layer 3 guide
  (p. 272); no switch printed it. A line "Number of Neighbors is ..."
  before it, if there is one, is passed over. OSPFv3 neighbours are not
  read at all.
- `if-index` of a port is computed, not read: no show command prints it.
  The administration guide of 08.0.30 gives 64 indexes for each module,
  which no command changes; four modules for each unit (2/1/1 is 257) is
  what an ICX 7750 stack answered over SNMP, not an ICX 6xxx. The
  management port, virtual interfaces and LAGs get none.
- `show inline power detail`, which tells the PoE firmware of each unit:
  the ICX6430-C12 of one unit prints the build after the version (`02.3.9
  Build 036`), served as the file names it (`02.3.9.b036`, a guess from the
  names of table 48); a stack's form, a unit per "On Stack N", is that of
  the command reference (p.1224).
- PoE on a stack: the capacity lines of several units are added up, on the
  guess that each unit prints one. The words of `Oper State` and
  `Fault/Error` other than On, Off and n/a are served as printed.
- The states of a BGP session other than the two seen (`neighborStates`,
  `summaryStates`), what a router image without `router bgp` answers (any
  refusal counts as "BGP is not configured"), a neighbour of one address
  family that carries the other, 4-byte AS numbers in the summary, and a
  summary whose time column holds more than one blank.
- `show chassis`: a power supply or fan that is absent or failed in words
  other than those of the stack ("status failed", "not present"); the
  state of the fan of a power supply is not served. Lines no parser knows
  are logged once and left out.
- `show interfaces brief`: a link state other than Up, Down and Disable is
  served in lower case as printed (an error-disabled port was not seen);
  loopback and tunnel interfaces were not seen and get the type `other`;
  a port name too long for its column was not seen.
- LLDP: a neighbour without a system name is keyed by its chassis id; the
  subtypes of chassis and port id other than "MAC address" and "interface
  name"; LLDP-MED items are passed over. With `lldp run` and no neighbour
  the switch is taken to print nothing. FDP and CDP neighbours are not
  read: both switches answered "Neither FDP nor CDP is enabled".
- `show mac-address` with static entries, and beyond a few dozen entries.
- `show vlan` with uplink and MAC-VLAN ports (read like the others), with
  a word other than Disabled after "Monitoring:", and with VLANs that are
  not port VLANs: their lines are logged and left out.
- Spanning tree: MSTP is not read; a VLAN that shares the tree of another
  (single spanning tree, a topology group) is taken to be named by the
  line "owned by VLAN"; the words of states and roles other than
  FORWARDING, DISABLED, ROOT and DESIGNATED are served in lower case as
  printed. "Last Chang" is taken as the seconds since the last change of
  the topology: it was the uptime where the count was 0.
- Neighbours: an ARP entry without a MAC address (not resolved) is left
  out, by a guess at how it is printed; the Status other than Valid is
  served in upper case as printed; the states of IPv6 other than the
  three seen; a VRF without entries; the age is not served (minutes for
  ARP and seconds for IPv6, by the look of the numbers).
- Routes: `show ipv6 route summary` was never typed. Where the switch
  does not know it, the table of IPv6 of the default instance is read
  whatever its size and cut afterwards; where it does, its first line is
  taken to be that of IPv4 with "IPv6". Several paths to a prefix are
  taken to stand on a line each (IPv4) or on further lines with a next
  hop (IPv6); a port other than `ve N` and `drop`; the types other than
  Be, D, C and S; routes of OSPF, RIP and IS-IS.
- `show stack stack-ports`: the drawing of the stack above the table is
  not read, so which unit a stack port leads to is not served; a ring, a
  stack port without a trunk and more than two units were not seen.
  `show interfaces stack-ports` is not asked: the interfaces area has
  those ports.
- `show boot-preference` with an order configured: its lines are taken to
  look like those of the default. `show license` on a switch that is no
  stack, and what `show ntp associations` prints without NTP or for a
  server that never answered (a line that does not fit is logged once).
- `show who`: telnet and outbound sessions, and items of a line other
  than user, client address and privilege, which are passed over.
- `show ip multicast group` on a router image, with static groups,
  sources or a group on a LAG; `show loop-detection status` with a VLAN
  or a port that was disabled for a loop (the status is served as
  printed).
- What `sim` prints for these commands is the captures' format with made-up
  values; `noBGP` in `sim` is made up. `sim` prints `show stack
  stack-ports` without the drawing, makes itself the root of every
  spanning tree, and does not know `show ipv6 route summary`.
- An SNMPv3 password stated by a client is compared with the digest the
  switch prints by RFC 3414 key localization (`fastiron.Localize`): MD5 or
  SHA-1 of the password repeated to 1048576 bytes, then of that around the
  engine ID. The privacy key is taken to be localized the same way with the
  hash of the authentication; the one capture prints the same digest for
  both keys of a user, as that gives. A privacy digest shorter than the key
  (DES and AES take 16 octets, so with SHA perhaps the first 32 of its 40
  digits) is taken to be the key's start; the ICX6430 on 08.0.30u prints 40
  digits for a SHA key and 32 for an AES key (seen). A password is 8 to 20
  printable characters: 8 at the least (admin guide p.155), 16 for MD5 and
  20 for SHA at the most (command reference of 08.0.90), and the ICX6430 on
  08.0.30u takes 20 for SHA (seen). A privacy password takes 16 at the most:
  the ICX6430 refuses a longer one with `Error: Priv password cannot be more
  than 16 characters.` (seen). The model takes 20 for each of them. A digest typed without
  `encrypted` would read as a digest to the model. A line that keeps one key
  (its mask) and changes the other is typed `auth md5 <password> priv
  encrypted des <digest>` or the other way round, a form the manuals do
  not show. The engine ID is read with `show snmp engineid` for each Set
  that states a password the switch holds a digest for; a failed read is
  `Unavailable`. `apply` and `icxconf` do not compare: a password they
  state types the user again each time. `sim` prints a password typed in
  clear text as the mask, not as a digest.

### Left out

- The syslog buffer (`show logging`): it is a log, not state. Its lines
  carry no year and no sequence number, the buffer wraps (303 overruns on
  the ICX6430), and a model of it would be a list that every poll
  rewrites. The messages reach a collector by syslog, which the gateway
  already listens to for configuration changes (`-syslog-listen`).
- Error-disabled ports: `show errdisable summary` printed nothing on both
  switches. The link state of the interfaces area and the count of loop
  detection are what is served.
- FDP and CDP (not enabled on either switch), OSPFv3, 802.1X and
  MAC-authentication sessions ("is not enabled"), DHCP snooping (no
  entry), `show ip multicast mcache` (software-forwarding counters of the
  groups already served), `show ip ssh` (the sessions of `show who`
  again), the per-port BPDU counters of `show span detail` (300 lines on
  the stack for two counters a port).

### Limits

- Polling cost with the defaults (`state`): the interfaces every 15 s
  (`show interfaces brief`, `show lag brief`), every fourth time with
  `show interfaces`, which was 5001 lines (236 kB) on the stack; LLDP, the
  MAC table, PoE, BGP and OSPF every minute; the hardware (six commands,
  `show media` among them) every 5 minutes. On the stack that is about 23
  commands and 7000 lines a minute, 5000 of them `show interfaces`.
  `state-detail-every` set to `0` leaves `show interfaces` out, and with it the
  counters, rates, MTU and VLAN mode. With `1` it runs every poll, with
  `4` about once a minute; the interval starts after each read ends.
- The further areas add, on the stack, about 19 commands and 400 lines a
  minute: spanning tree every minute (`show span`, 180 lines, and `show
  802-1w`, 6), neighbours every minute (`show arp` and `show ipv6
  neighbor`, each again per VRF, and `show vrf`: 66 lines), routes every
  minute (the summary and the table of each family, `show vrf` and the
  two tables per VRF: 7 commands, 95 lines), system every minute (`show
  ntp associations`, `show who`: 40 lines), multicast and loop detection
  every minute (a command each), VLANs every 5 minutes (`show vlan`, 45
  lines), and four more commands of the hardware every 5 minutes (42
  lines). `show vrf` is asked by four areas, each time anew.
- A routing table is read while it has at most `state-max-routes` routes
  (4096) in one family of one instance; above that the family is served
  with `routes-total` and `table-omitted`, and its table is not asked
  for. 0 asks for no table. The neighbour tables have no limit, and the
  switch prints all of them (up to 4096 ARP entries on the ICX6430).
- A change of the topology, a neighbour or a route is seen at the next
  read, up to a minute late. `topology-change-epoch` is worked out like
  the time a BGP session came up, and kept while it moves by 5 s or less.
  The uptime of a route is served as printed and changes as it grows.
- Sessions (`show who`) include the gateway's own two, the one that
  reads the state marked `own`.
- Between two reads of `show interfaces` the counters and rates served
  are those of the last one, under the time of the later read of the
  table. A read of the interfaces fails as a whole when `show interfaces`
  does: a switch too slow for `state-timeout` serves no interfaces until
  the detail is turned off.
- ON_CHANGE on counters, rates and a unit's uptime reports at every read;
  SAMPLE is the fitting mode. A change of a link is seen at the next read
  of the table, up to 15 s late, and one that comes and goes between two
  reads not at all.
- The MAC table is read whole and cut to `state-max-macs` entries (4096),
  lowest VLAN and address first, with `truncated` set; the switch prints
  all of it all the same. The LLDP and BGP tables have no limit.
- The time a BGP session came up is worked out from how long the switch
  says it is up, and kept while it moves by 5 s or less; a session that
  flaps back within that keeps its old time.
- The state session is one more SSH session on the switch, beside the
  one for the configuration, and types `skip-page-display`, show
  commands and nothing else. When the state session is lost,
  the next read opens another, at most every 30 s; data is withdrawn after
  three intervals of failed reads (a path into the area is then
  Unavailable, the root leaves the area out).
- Ping and Traceroute need a third SSH connection for the duration of
  the probe. Whether the ICX6430 takes it is untested. It rejects
  overlapping handshakes, so CLI dials take turns per target. An SCP
  copy uses a separate connection outside that turn.
- An area whose first command the switch does not know is served empty and
  asked again an hour later, not at the next poll; one the switch does not
  run (LLDP off, no OSPF, no IGMP snooping, no loop detection) is asked at
  every poll. A single command the switch does not know (`show stack` on
  an ICX6430, `show vrf` on a switch image) is logged once per area, its
  part left out, and asked again an hour later; a switch that learns it
  earlier, a unit that joins a stack, is seen that much later.
- With `record` the state session is recorded as well, a file per
  session, and grows with every poll.
- A Get of an area that has nothing to tell answers `{}`; the root leaves
  the area out. "No PoE ports" and "the command printed something no
  parser knew" are told apart by the area's `skipped` in
  `icx-gnmi-gateway-oper` at the empty target, by the metric
  `icx_gnmi_state_skipped_lines`, and by the log.
- The status of an area (`icx-gnmi-gateway-oper`, at the empty target)
  tells when it was last read and how many reads failed, not why: the
  error is in the log only.
- A line of a show command equal to the prompt can end the read early,
  where a piece of the output ends with it (a system description of an
  LLDP neighbour could hold one).

### To check on the first run against a switch

- How long `show interfaces` and `show media` take on a stack, and what
  they do to the CPU (`show cpu` is itself read every 5 minutes, and its
  first line counts from the last call).
- That the state session and the gateway's both survive a Set with the
  reload guard.
- The log for "does not fit the model" lines on a stack and on a router
  image: each names output a parser did not know. The ICX6430 logged
  none, every area read.
- `show inline power` on a PoE stack, `show ip ospf neighbor` with
  neighbours, `show lldp neighbors detail` with LLDP on and no neighbour,
  BGP sessions in other states.
- `if-index` against `ifDescr` of the switch over SNMP, on a stack for a
  port of the second unit, and against the interfaces its sFlow samples
  name.
- Whether the router image knows `show ipv6 route summary` (the log names
  it once if not), and what the further areas cost: `show span` on a
  switch with many VLANs prints a table per VLAN.
- `show snmp engineid`, whose output no capture holds: the parser reads
  "Local SNMP Engine ID: <hex>" as the admin guide prints it (p.159). Then
  that `snmp-server user u g v3 auth md5 <password> priv des <password>`
  prints the digests `fastiron.Localize` gives for that engine ID, with SHA
  and AES too, and whether a privacy digest with SHA has 32 or 40 digits;
  that `no snmp-server user <name> <group> v3` removes a user with keys;
  and that a line with one key as a password and the other after
  `encrypted` is taken.

## Clients and metrics

Who may call the gateway (`auth/`, `gateway/access.go`) and what it tells
of itself (`internal/metrics`, `gateway/metrics.go`).
gnmic and Telegraf have talked to it (see "gnmic and Telegraf"); no
Prometheus server has scraped it.

- Three roles, each with those below it: `read-only`, `read-write` (Set,
  and with it the save a Set asks for; Ping and Traceroute of gNOI System)
  and `admin` (Reboot and CancelReboot of gNOI System, Install and Activate
  of gNOI OS, whatever is installed: an image, boot code or PoE firmware; a
  Set of the gateway itself; of gNSI, Rotate, AddProfile, DeleteProfile and
  GetIntegrityManifest of Certz, Rotate of Authz, the rotations of
  Credentialz and Acctz). The other calls of gNSI (GetProfileList and
  CanGenerateCSR of Certz, Get and Probe of Authz, CanGenerateKey and
  GetPublicKeys of Credentialz) need `read-only`. A service states its
  roles as `gnmi.Roles`, `gnoi.Roles` and `gnsi.Roles` do. A method that states no role is
  refused to everyone, also by a gateway without authentication. The gNOI
  methods that are not implemented state `admin`, so that a caller below it
  gets PermissionDenied and not Unimplemented.
- `-tls` is required. An empty TLS directory gets a self-signed server certificate.
- A gateway without authentication (neither `ca.crt` in `-tls` nor credentials in `-secrets`)
  gives every caller the highest role, `admin`, and so serves the host
  alone: it starts only where `-listen` is a loopback address given as an
  address (`127.0.0.0/8`, `[::1]`; not `localhost`, not `:9339`, not an
  unspecified address), which is also the default, `127.0.0.1:9339`. No
  flag lifts that: a gateway to be reached from elsewhere authenticates its
  clients, or is reached through a tunnel to the loopback address. Every
  process and every user of the host then has `admin`, boot code included;
  the warning at the start says so. A gateway that serves only a file
  (`config`) is held to the same rule, though it changes nothing.
- A role covers the whole tree: no role is bound to a path or a model.
- Every secret that is no list key reads as its mask over gNMI, for every
  role: an encrypted key can be decrypted (see Secrets), and an SNMPv3
  digest authenticates as it is. A Set that states the mask keeps the
  secret the switch holds there; one that states it where the switch holds
  none is refused. A subscription sends nothing where a secret alone
  changes. A masked list key, an SNMP community, reads as the switch
  prints it.
- The credentials file holds secrets as text unless the operator writes
  `sha256:<hex>`; the hash is unsalted, which is fine for a random token and
  weak for a password a person chose. A secret holds no blank.
- Credentials sent with a call come before the certificate of its
  connection: they name the caller and give the role, also a lower one than
  the certificate's. Where the gateway has a credentials file, credentials
  that are sent must be valid, also beside a valid certificate; without one
  the metadata is not looked at.
- With `ca.crt` in `-tls` and credentials a certificate is asked for and
  not required (`-require-client-cert` requires it). A client of Go then
  sends no certificate of a CA the gateway does not name, and is treated
  as one without a certificate: Unauthenticated, not a failed handshake.
- A stream is admitted when it opens. A Subscribe runs on after its token
  expires or leaves the file, and after its certificate expires.
- No revocation of certificates (CRL, OCSP): a certificate is taken out by
  its `cert` line where roles come from lines, by a new CA otherwise. The
  credentials file is read again when it changes; the server certificate,
  its key and the client CA change only through gNSI Certz (below).
- gNSI keeps what was rotated in `-tls`, `-secrets` and `-settings`.
  Certz has one profile,
  `system_default_profile`, the TLS of the gateway: its certificate, from a
  key sent with it or one the gateway made for a CSR (RSA, ECDSA, Ed25519),
  and the CAs of client certificates. An admin token or password can
  install the first CAs through Certz. An upload is
  served to new connections at once and taken back when the stream ends
  without Finalize, so it is in force for as long as a client holds its
  stream open, as gNSI has it; a finalized one is written to `tls.crt`,
  `tls.key` and `ca.crt` in `-tls`, and its versions to `certz.json` in
  `-secrets`. Connections that are open keep the TLS they began with.
  Refused: a certificate not valid now, whose extended key
  usage lacks serverAuth or with an RSA key under 2048 bits, a trust
  bundle with a certificate that is no CA, further profiles, PKCS#7
  bundles, revocation lists, authentication policies and existing
  entities. The chain of a certificate is not checked; a test handshake
  before the Finalize is. One rotation runs at a time. Rotate needs
  `admin`.
- Authz takes a gRPC authorization policy (gRFC A43) for the default
  profile and narrows what the roles admit: a call needs its role and the
  policy. A principal is the name of the caller (its line in the
  credentials file, or the name of its certificate); a caller of a gateway
  without authentication matches no principal. A policy that denies its
  uploader Rotate is refused; one that shuts everyone else out is taken,
  and the file `authz.json` in `-settings`, removed before a restart, lifts
  it. An upload is enforced at once and taken back when the stream ends
  without Finalize, so it is in force for as long as a client holds its
  stream open. The values of a header are matched joined by commas, as
  gRFC A43 has it. A call that reaches a switch (gNMI Get, Set and
  Subscribe, gNOI, Credentialz) is decided once its switch is known, which
  the policy sees as the header `x-gnoi-target`, from the prefix in gNMI,
  never as the caller sent it; another call has no such header. Probe
  answers for the policy alone, not the roles; it sees no headers, so a
  rule with `x-gnoi-target` never matches it. `audit_logging_options` are taken and not used.
- Credentialz works on the switch a call names in `x-gnoi-target`, as
  gNOI does. Client keys: the switch takes one list for every account, so
  the RSA keys of 2048 bits of all accounts of a request make it, each
  with its description as its comment, without options, at most 16; they
  are copied at once and the keys before copied back when the stream ends
  without Finalize, or when the gateway stops. Keys are not copied while
  an image is. The accounts a request names are read from the switch when
  it comes. Passwords, as text, are set at the Finalize, as a change of
  the configuration: the switch prints none, so one set before could not
  be set back. A password takes what a Set takes, and not the mask
  `.....`. The account the gateway logs in with is refused. Host keys:
  `generate_keys` for RSA 2048 replaces the RSA key and removes the DSA
  key, which only a switch reached over its console does; the gateway
  reaches switches over SSH only, so it always refuses that
  (FailedPrecondition). A program that reaches a switch over its console
  through the library and checks the switch against a host key it was
  given still checks that key after the RSA key is replaced: its SSH
  sessions fail until it is given the new one. `generate_keys` for no key
  removes the DSA key alone; while the gateway checks the switch against
  its DSA host key, removing it is refused. Neither is taken back. A line
  the switch refuses is `FailedPrecondition`, a session that fails
  `Unavailable`. `GetPublicKeys` tells the `host-key` the gateway checks,
  none with `known-hosts` or with a key kept on first use, whose removal
  is not refused either. Versions and creation times are not kept; SSH
  CAs, principals, server certificates, allowed authentication types and
  GLOME are Unimplemented.
- Acctz (and AcctzStream, `admin`) records each call when it is admitted
  or refused, not when it ends; a call refused for its switch is recorded
  admitted, then refused with the switch in `component_name`, and the
  config lines a call types on a switch together, one record of them per
  batch, under the task ID of the call, the target in `component_name`,
  cut at 16 KiB. A line that holds a secret is recorded as a placeholder.
  A record holds the request of a unary call or of a stream the client
  sends one request on (Ping, Traceroute), none of a stream the client
  streams on, and none past 16 KiB; of a gNMI Get or Set only its paths,
  no value, with the values of secret list keys (an SNMP community)
  masked; none of gNSI, whose requests hold keys and passwords. A token
  has no authentication type of Acctz: it reads as unspecified. The last
  4096 records are kept in memory, none over a restart; refusals of
  callers that did not authenticate take at most 512 of them, so a flood
  of those lets go of the oldest of them alone. A record is stamped no
  earlier than the one before it, so after the clock steps back several
  share a time, and a subscriber that starts at the time of one is not
  sent the others.
- A TLS handshake refused for the client certificate is counted in
  `icx_gnmi_auth_failures_total` and logged, with the address it came
  from; one that fails for another reason (no TLS, a dropped connection)
  is neither. A client that sends no certificate where one is required is
  told `bad certificate`, not `certificate required`: the gateway requires
  it after the handshake verified what was sent, so that it can count it.
- A call refused is logged with the address it came from, at Info for one
  without valid credentials: a port open to a scanner fills the log. No
  limit on attempts.
- The log lines of a Set name the caller (`by`, `auth`): those of the
  change, of its guard and of a session it opens, and the line of a Set of
  the gateway that changes the targets. A Set refused before a line is
  typed is logged only when the gate refuses it.
- The metrics listener is plain HTTP without authentication; it tells
  the name of the switch, counts and times, no configuration, and takes no
  request that changes anything. It listens nowhere unless `-metrics-listen`
  says where, and then on exactly that address, every one for `:9100`: the
  rule of `-listen` is not applied to it.
- `icx_gnmi_sets_total` counts the Sets that had their turn on the switch.
  One refused for its paths or values before that shows in
  `icx_gnmi_rpcs_total` by its code only.
- `icx_gnmi_config_last_read_timestamp_seconds` and
  `icx_gnmi_state_last_read_timestamp_seconds` are times, not ages: the age
  is `time()` minus them, which a scrape of a gateway that hangs cannot get
  wrong. The read duration of an area is that of its last read, a gauge;
  only RPCs and Sets have histograms.
- `icx_gnmi_state_skipped_lines` counts kinds of output left out by the
  last read, at most 12 (`maxSkipped`), not lines.
- The label `target` is the name of the target: as given in `gateway.json`. The metrics of
  RPCs and of authentication carry the switch the gate was told the call
  reaches, as the targets stand when the call ends; it is empty for the
  gateway itself, for a call refused before that, and for a name no target
  has, which a caller chooses freely: a Subscribe whose switch a Set of the
  gateway removed is counted, its whole time, without it.
  `icx_gnmi_rpcs_in_flight` has no target: a call names it after it
  starts.
- Syslog datagrams from an address that no target sends from are counted
  in `icx_gnmi_syslog_dropped_total`, without a target.
- `icx_gnmi_build_info` reads Go build information. The version and revision
  labels are empty when the build does not supply them.
- The tests of `gnmi` hung once, with no processor time for six minutes,
  in 4 runs of `go test ./...`; 18 runs of the package alone and 9 under
  Bazel passed. Which test hangs is not known.

### gnmic and Telegraf

gnmic 0.50.0 and Telegraf 1.40.4 (`inputs.gnmi`, `inputs.prometheus`) were
run against the gateway in front of two `sim` switches (the ICX6430 capture
on a switch image, the ICX6610 stack capture on a router image, both with
operational state): one target on loopback using the old cleartext
transport, and two targets with TLS, tokens, a password, client
certificates and the metrics listener. No `gnoic`, no Prometheus server.
Against the ICX6430 on the old loopback transport, reading only:
gnmic Get of every area of state, of the configuration and of both models
of the empty target; a stream on change of a leaf of the configuration,
which ended `Unavailable` when a Set of the gateway changed the switch's
target and found it again once called again; a stream of the status at
the empty target through such Sets.

- Held with gnmic: Capabilities; Get of leaves, containers, list entries
  with `/` in a key, the root, with a prefix, an origin, a module prefix on
  an element, each data type and encoding; wildcards (`[name=*]`, a list
  without keys, `*`, `...`); Set update, replace and delete from values and
  from JSON and YAML files, a Set the model refuses and one the switch
  refuses (taken back, `Aborted`), the save leaf; Subscribe once, poll and
  stream in every mode, with heartbeats, `suppress-redundant` and
  `updates-only`; a stream that saw a VLAN of another session come and go,
  a link change, and the switch restart; each role by token, by password
  and by certificate, and the refusals. Its collector mode wrote events to
  a file and served them to a Prometheus scrape.
- Held with Telegraf: sample and on-change subscriptions with and without
  list keys to counters, states and configuration for two minutes, on both
  targets, by password and by client certificate; path keys became tags;
  with PROTO, its default, counters were integer fields, decimals floats,
  booleans booleans. `inputs.prometheus` parsed every metric of
  `/metrics`; scrapes typed no command on the switch.
- Telegraf and gnmic take the strings that JSON and JSON_IETF hold for
  `counter64` and `uint64` for text: string fields in Telegraf and in
  gnmic's events (its Prometheus output converts them). With JSON_IETF
  both put the module name into the field name
  (`icx_interfaces_oper:rx_bytes`). A collector asks for PROTO.
- Telegraf sends no bearer token: it authenticates by `username` and
  `password` or by a client certificate. Its target is that of the plugin
  instance (`target`), one instance per switch. Two subscriptions of one
  instance that name the same leaves (`interface[name=*]/counters` and
  `interface/counters`) share the fields between their measurements.
- gnmic with a configuration file sends a target only for a subscription
  with `set-target: true` (or `target`); without, the gateway answers
  `NotFound`, which gnmic logs only with `--log`
  and retries every 10 s, as it does for a sample interval below a second.
- gnmic's `--update-value` sends `null` for `[null]` and a string for
  `["1/1/5"]`: a flag is set with `true`, a leaf-list with
  `--update <path>:::json:::<array>` or from a file. `--format flat` fails
  for `set` and `capabilities` after the call, with exit status 1 for a Set
  the switch holds. A key value like `1/1/*` is no wildcard.
- Each model tells its revision as its version in Capabilities. The
  revision is a date set by hand (`fastiron.YANGModule`,
  `device.StateModule`, the state areas, the gateway's own modules).
  `bazel run //:generate -- -release` records the revisions of a release
  in `yang/revisions.txt`; `bazel run //:generate` then refuses a generated
  module that changed under a recorded revision. Until the first release
  there is no such file and nothing is checked. `icx-gnmi-state`, which is
  written by hand, is not checked, and a change of a model that leaves its
  module's text as it is needs no new revision.
- Not tried: gNOI from a third-party client, a client across a restart of
  the gateway, runs longer than a few minutes, TLS 1.2 only clients, gnmic
  `set --request-file`, `diff` and `generate` (the YANG files were not
  loaded into gnmic), and against a switch a Set of its configuration,
  once and poll subscriptions, TLS and Telegraf.

## Several switches

One process serves several switches (`gateway.json` in `-settings`, `gateway/targets.go`,
`gnmi/router.go`). Tested against fake switches only: no gateway has served
two switches.

- A request names its switch in the target of its path prefix, also on a
  gateway of one switch. A missing or empty target names the gateway, not
  a switch. A switch path on the gateway or an unknown target is `NotFound`. A target in a path that is not the prefix is
  `InvalidArgument`. `*` is no target: no request, subscription list or
  wildcard spans two switches, and a collector subscribes once per switch.
- A response carries the prefix of its request, target included.
- Capabilities tells the models of all targets together. A target that
  serves a file, or a switch with fewer areas of state, lacks some of them:
  a path into such a model is `NotFound` there.
- The targets file is JSON, read at the start if present. A gNMI Set of the
  empty target, by an admin not limited to some switches, creates or changes it: the
  module `icx-gnmi-gateway` lists each target with the members the file
  states for it, a boolean flag as a boolean and every other as text. The
  gateway retires each switch the Set changes or removes, so that a call
  that would start a change of it is `Unavailable`, and waits for the
  change in progress on it. It then rewrites the file (a new file renamed
  over it, its mode kept), stops those targets, and starts each added or
  changed one; the others go on. The subscriptions of a target that stops,
  POLL ones too, end `Unavailable`. A Set is refused that
  changes or removes a switch with a reload that may be
  pending, or with an install, a Credentialz rotation, a ping or a
  traceroute running; that gives two switches one syslog sender; and that
  names a `known-hosts`, `record` or `config` path not already trusted
  for that target or in its defaults. A Set can pin a `host-key`, which
  replaces any first-use key. Changing `switch` drops the learned key and
  requires passwords to be restated rather than kept as `redacted`.
  A Set may change defaults but not process flags. Beside it the empty target serves
  the read-only `icx-gnmi-gateway-oper`: per target whether it is a
  switch or a file, when its configuration was read, whether a session is
  open, why its reads fail and how often they did, the image it runs, its
  guard status, and per area of state its status, last read, failed reads
  and output left out. It is worked out from what the gateway holds, once a
  second and after each Set of the gateway, and asks no switch. A Set rewrites the file without preserving formatting. A Set is refused while the file differs from what
  the gateway read or wrote last: an edit by hand needs a restart, which
  ends the subscriptions of every switch. Paths in the file are relative to the
  working directory. A file target inherits `poll`, not switch settings.
- Changes to secrets and settings are separate writes. If the targets file
  write fails, new passwords may already be stored. If deleting obsolete
  passwords or learned host keys fails, they remain in their store.
- Two targets of one switch are refused where they give `switch` alike;
  one given by name and by address is not seen, and would be changed by
  two Sets at once.
- `/readyz` is 200 once one target has a configuration to serve, so that
  a switch that is down does not take the gateway out of service for the
  others; its text lists every target, and `/readyz?target=<name>` is that
  of one. Nothing tells that every target was tried once: right after the
  start the gateway is ready with its first switch read, and answers
  `Unavailable` for the others until they are.
- The syslog listener is one for the process and tells the switches apart
  by the address a datagram comes from. Two switches behind one address
  (NAT, a relay) are refused at the start; so are two whose `switch` is a
  name that resolves to a common address. The name of a switch is resolved
  at the start, and when a Set of the gateway adds or changes its target,
  where `syslog-sender` gives no address: a resolver that does not answer
  delays the start of the whole gateway, or that Set and every other Set
  of the gateway, by up to 30 s, the switches resolved side by side, and
  one that fails, or does not answer in that time, ends the start or
  refuses the Set.
  Without `-syslog-listen` nothing at the start waits for a switch or a
  resolver.
- Secrets, host keys and record directories of every target are read and
  opened at the start, and those of a target a Set of the gateway adds or
  changes when it is made. A switch missing `password.<target>` prevents
  startup or causes the Set to fail with `InvalidArgument`.
- A switch Set that changes the gateway's login or super-user password
  needs the clear value. The gateway checks it on a fresh SSH session
  before keeping it. Failed confirmation leaves the old secrets and any
  guard reload in place. Without a guard, a failed rotation may need
  console recovery. A stop before the guard is cancelled leaves the old
  secrets for the reload; a stop after cancellation can leave the gateway
  secrets, running configuration and startup configuration out of sync.
  With `save: false`, save the switch before reloading it.
- The switches share the process: its memory, and the limits of the gRPC
  server. No limit keeps the subscriptions or the Sets of one switch from
  using what the others need. A panic in a call is answered `Internal`, one
  in reading a switch or an area of its state is a failed read; each is
  logged with its stack. One elsewhere in the goroutines of a target ends
  all of them.
- A line of the credentials that ends in `targets=` (`core-*,edge-1`: names,
  beginnings followed by `*`, ends after `*`) limits its caller to those
  switches with its one role; another role on other switches is another
  line, with another token. `-client-cert-role` reaches every switch. A
  call of such a caller reaches its switches with gNMI Get, Set and
  Subscribe, every gNOI call and Credentialz; Capabilities too, which
  tells the models of every switch; nothing of the gateway itself (Acctz,
  Certz, Authz, a gNMI request without a target). A switch it may not
  reach is `PermissionDenied` before the gateway tells whether it serves
  it, and one its patterns name that is not served is `NotFound` with the
  names of the switches it reaches alone; a gNOI or Credentialz call
  without a switch is `PermissionDenied` too. The gate decides a call to a switch once the
  service read which; a service whose call succeeds without telling it is
  `Internal`.
- The serial console is no way to a switch of the gateway, in the targets
  file as on the command line.
- A gNOI request has no target. A call names its switch in the gRPC
  metadata `x-gnoi-target` (`auth.TargetKey`), also on a gateway of one
  switch: a call without it is `InvalidArgument`, with the names of the
  targets its caller reaches; a target that is not served is `NotFound`, one that serves a
  file `Unimplemented`. The key is this gateway's own, and vyos-gnmi's: no
  convention was found to follow (gnmic 0.50 has none in its source, and
  its proxy relays no gNOI), and whether `gnoic` can send metadata was not
  tried.

## Reboot, save and software

What gNOI System and OS, and the save a Set asks for, do on a switch
(`gnoi/`, `device/reboot.go`, `device/save.go`, `device/firmware.go`,
`device/install.go`, `device/packages.go`, `session/scp.go`). All of it ran
against `sim` only: no switch was restarted, saved or given an image, boot
code or PoE firmware by this code. The gateway always serves gNOI. What
`sim` does there (`sim/flash.go`,
`sim/firmware.go`) is written from the manuals and from guesses, named
below. A page is one of the guide named: the upgrade guide is that of
08.0.30d, the admin guide and the command reference those of 08.0.30p, the
security guide that of 08.0.30n.

### What is done

- Reboot types `reload` and answers its question with y; with a delay
  `reload after dd:hh:mm` and the flash the boot preference names first
  (`show boot-preference`), then reads `show reload` back. The switch counts
  in minutes: a delay is rounded up, and one under a minute is a minute.
  COLD is the one method; the others, and subcomponents, are
  `InvalidArgument`. `reload at` is not used: it needs the clock of the
  switch to be right (admin guide p.104).
- A switch whose running configuration differs from the saved one is not
  restarted unless `force` is set: the reload boots the saved one. The
  comparison is that of `/gateway/saved/differs`, made anew before the
  reload; lines the grammar has no command for count as a set, each with
  the kind of block it stands in: one printed otherwise in the two
  configurations is a difference, one moved within its block, or to
  another block of its kind (another interface), is none. For a delayed
  reboot the check is made when it is scheduled; what is changed on the CLI after it is
  lost, and Sets are refused until it has run.
- A reboot is not scheduled over another reload, whoever scheduled it, and
  neither replaces nor is replaced by the guard of a Set: while it is
  scheduled Sets are refused (the guard would replace it with its own
  `reload after` and then cancel it). It shows as `requested` in
  `/gateway/reload/guard/status`. A gateway that restarts in between finds
  it as `scheduled`, one it did not schedule, and treats it so: saves are
  refused then.
- CancelReboot types `reload cancel` for any reload the switch shows: the
  one a client asked for, one of others, and the guard reload a failed Set
  left pending. The last is the dead-man switch of that Set; cancelling it
  is the act the refusal of a Set asks an operator for, and takes `admin`.
- RebootStatus asks `show reload` and tells what the gateway has seen:
  `count` is the restarts seen since the gateway started, by the uptime, not
  those of the switch. A reboot counts as done when the uptime tells a
  restart; one not seen within 15 minutes of its time, or a switch that
  still answers with its old uptime 2 minutes after, is told as failed.
  While a restart is awaited the configuration is withdrawn and the switch
  is tried every 5 seconds.
- Time reads `show clock`, which the ICX6430 prints as the manuals print
  the time of `show version` (`12:25:47.248 GMT+00 Tue Dec 01 2026`; admin
  guide p.45), and served it within a few milliseconds of the host's
  clock. SetPackage, KillProcess and
  SwitchControlProcessor are Unimplemented.
- Ping types `ping dest count n timeout ms [size b] [no-fragment]
  [numeric]` on its own session. The command ran on an ICX6430 on
  08.0.30u, with replies, without, with `no-fragment`, to a name that
  does not resolve (`NotFound`) and to an address of its own, where it
  prints only "Ping self done." and every packet counts as answered.
  That switch image takes neither `vrf` nor `source`, which the command
  reference names: it prints the usage and waits with the line typed
  again, so on a switch image, and on one whose kind is not known yet, a
  network instance other than the default and a source are
  `InvalidArgument`. On a router image Ping types `ping [vrf v]
  dest [source a] count n ...`, as the command reference has it; that was
  never tried on a switch. A target that reads no state refuses it
  (`FailedPrecondition`); one Ping or
  Traceroute runs on a switch at a time, and another is
  `ResourceExhausted`. The switch prints the replies when it is done, so
  the responses come at the end, not one by one. IPv4 only; a
  destination is an address or a host name with a domain (one without
  could read as a keyword). A count of 0 is 5 (the switch's own is 1); a
  count of -1, an interval and IPv6 are `InvalidArgument`, and so is a ping
  that may take more than 4.5 minutes, waits and count together; one the
  switch does not finish in its time is `DeadlineExceeded`. A host name
  is at most 253 characters, a VRF name 64 (a bound of the gateway, not of
  the switch). A client
  that goes away, or a ping the switch does not finish in its time, has it
  stopped with Ctrl-C, which the switch offers ("Type Control-c to
  abort"). The gateway waits up to the timeout of a command for the
  prompt, then closes the probe session. On the ICX6430 on
  08.0.30u Ctrl-C stops a ping within 30 ms: the switch prints "^C" and
  its prompt. Until the session closes, another probe is still
  `ResourceExhausted`. It needs `read-write`: it changes nothing, but sends from
  the switch.
- Traceroute types `traceroute dest [numeric] minttl n maxttl n timeout s`
  as Ping types ping: on its own session, the responses at the end,
  IPv4 only, for `read-write`. The ICX6430 on 08.0.30u takes its options
  in this order and no other, which is not the order of the admin guide,
  and has neither `vrf` nor `source-ip`; they are refused as for Ping. On a
  router image Traceroute types `traceroute [vrf v] dest ... timeout s
  [source-ip a]`, the L3 guide's words in the order the switch image
  keeps; that was never tried on a switch. The switch counts its
  wait in seconds, up to 120, sends 3 probes to each TTL and stops at the
  destination; a trace that may take more than 4.5 minutes, as one of
  more than 45 hops at the default wait, is `InvalidArgument`, and so are
  a max_ttl of -1, `do_not_fragment` and TCP. ICMP, the default of the
  request, and UDP stand for the probes the switch sends, whichever kind
  they are. ASNs are never looked up. Ctrl-C stops it as it stops a ping;
  the switch prints "^C", "Trace Route aborted!" and its prompt. Without
  `do_not_resolve` the switch looks up the name of each hop, which may
  take 5 s per hop up to 5 minutes in all; a trace that needs longer is
  cut off. A hop whose answer is not understood is `UNKNOWN`, and the rest
  of the trace stands.
- A Set that writes `true` to `/gateway/control/save` runs `write memory`
  in the turn of the session, after the changes of the same request where
  it has any. It is refused while a reload is armed, pending or scheduled by
  others, and allowed before a reboot a client asked for. The leaf is
  `config true` in a module that is otherwise state, holds no data, and is
  an action in the clothes of a leaf: YANG has `rpc` and `action` for this,
  which gNMI cannot call. A custom gRPC service was the other way; it needs
  generated code (protoc) on both sides and a client that knows it. gNOI has
  no call that saves. It runs in the turn of the changes of its request, so
  no other request comes in between; with `save=true` the changes are
  saved once.
- Install takes the whole file into memory (up to 64 MB) before any of it
  goes to the switch; a second Install for the switch is refused before it
  sends its file. It then copies it by SCP over an SSH connection of its
  own and waits until the switch shows it. The request has no hash: the
  metadata `x-gnoi-sha256` may carry one, checked before the copy.
  SyncProgress tells of the copy to the switch, as the request has nothing
  else for it.
- What a file is, its `version` tells: the name of the file as the manuals
  name the files of a release, with or without directory and suffix, in
  Install, Activate and Verify alike. `ICX64S08030u.bin`, `FCXR08030u.bin`
  is an application image (platform, S or R, five digits of release; admin
  guide p.89, table 16), `kxz10105.bin`, `grz10100.bin` boot code (three
  letters, five digits; same table), `icx64xx_poeplus_02.1.0.b004.fw` PoE
  firmware (admin guide p.318, table 48). A name that is none of them is
  INCOMPATIBLE, as is a suffix of another kind. The request has no field
  for the kind of a package; a metadata key for it would be one more thing
  to state wrongly beside a name that tells already, and System.SetPackage
  has neither the progress nor the answers of Install. The name is what the
  client says: the file is not read, and one under the name of another is
  told apart by the switch alone (and, for boot code, by its size: more
  than 2 MB is none).
- What is not done on a name alone needs the metadata `x-gnoi-acknowledge`
  on the call, with `boot-code`, `poe-firmware`, `image-kind` or `release`,
  several with commas or in several values; a word that is none of them is
  InvalidArgument. Without it the Install is INCOMPATIBLE and says which
  word, before any of the file is asked for; Activate is
  FailedPrecondition.
- An application image goes to the code flash the switch does not run
  (`scp -t flash:primary|secondary`, upgrade guide p.30, security guide
  p.101) and is there once `show flash` tells of an image of its size in
  that flash of every unit, whose file name is the label asked for. It must
  have the platform of the software the switch runs. One of the other kind
  (R for S or the reverse) needs `image-kind`, and is refused on an ICX6430
  whatever is acknowledged: it has no router image (admin guide p.89,
  upgrade guide p.15). One of another release needs `release` and the boot
  code check below. A release before 08.0.00 is refused: it is reached with
  `downgrade_to` and the legacy configuration (upgrade guide p.37), by
  hand.
- Boot code and release. The manuals name no boot code for a release: they
  refer to the release notes ("Software image files for Release 08.0.xx",
  upgrade guide p.11 and p.23; admin guide p.89), which are not among them.
  The table of the gateway (`families` in `device/packages.go`) therefore
  holds only what switches were seen to hold: release 08030 with boot code
  10.1.05 on the ICX6430 and ICX6450 (`kxz`; an ICX6430-C12 on 08.0.30u
  shows `10.1.05T310`), and with 10.1.00 on the ICX6610 and FCX (`grz`; an
  ICX6610 stack on 08.0.30u shows `10.1.00T7f5 (grz10100)`). That these are
  the versions the release notes of 08.0.30 name, and not merely ones that
  work, is not checked. With it:
  an image of a release in the table is taken only where every unit holds
  that boot code or a later one, else the error names the file to install
  first (`kxz10105.bin`); an image of a later release than the one running
  that the table lacks is refused; an image of an earlier release (from
  08.0.00) is taken with the boot code as it is ("it is not mandatory to
  load an earlier version of the boot code", upgrade guide p.37). Activate
  checks the same again before it sets the boot preference.
- Boot code goes to `flash:bootrom` (`pscp grz07302.bin
  terry@10.168.1.50:flash:bootrom`, upgrade guide p.29) under its file name
  and is there once the Boot-Monitor line of `show flash` tells its version
  in every unit (upgrade guide p.28 step 4). It needs `boot-code`, is
  refused unless its three letters are those of the model, its version is
  one the table names for that family (so today exactly `kxz10105` and
  `grz10100`), and it is not older than what the release the switch runs
  needs; where the table does not know that release, none older than the
  one installed is loaded. A stack whose units show boot code of several
  kinds (the `T310`, `T7f5` after the version) is refused: the boot code of
  a mixed stack is loaded by hand (upgrade guide p.35). Boot code the units
  hold already is Validated without a copy. Nothing reloads the switch: it
  starts with the boot code at its next reload, in the order of the upgrade
  guide (p.26: boot code, flash code, reload).
- PoE firmware goes to one unit (`pscp firmware
  hostname@management-ip:firmware:stackid:stack-id` "for FCX, ICX 6430, ICX
  6450, ICX 6610", admin guide p.321; "in a stack, you must install the PoE
  firmware on each individual member unit", p.320), which the metadata
  `x-gnoi-stack-unit` names; a switch of one unit needs none. No TFTP
  server is involved: the other ways (`inline power install-firmware
  stack-unit N tftp|scp`, command reference p.473 and p.474) make the
  switch fetch the file from a server, which the gateway is not. It needs
  `poe-firmware`, the product of the model in its name (`fcx` on FCX and
  ICX6610, `icx64xx` on ICX6430 and ICX6450, `icx64xxc12` on the
  ICX6450-C12; table 48), and a unit of which `show inline power detail`
  tells a firmware version. It is there once that command tells the version
  of the file for the unit, for which the gateway waits 25 minutes: the
  unit programs "around 6 minutes" or 12 and gives up after 20 (p.318 to
  p.321), and powers no port meanwhile; a switchover must not happen. The
  ICX6430-C12 is refused: the table has a line for the "ICX 6450-C12" and
  one for "ICX 64xx", and does not say which of them it is.
- Activate is for an application image. For boot code and PoE firmware it
  is InvalidArgument: the switch starts with the boot code of its boot
  flash at the next reload, and a unit runs its PoE firmware once Install
  has Validated it. Verify tells the label of the image the switch runs and
  nothing of the other two: their Validated is what verifies them, and
  `/hardware-oper/unit/image-file[name=boot-monitor]/version` and
  `/poe-oper/unit/firmware-version` serve what the switch shows.
- A change of the kind of image. The manuals do not say what becomes of the
  configuration of a switch image under a router image or the reverse; they
  say only that the two are other images of one release (admin guide p.89),
  that another kind may need another licence (upgrade guide p.24; the
  router image of an ICX6610 and FCX routes without one, licensing guide
  p.69 and p.72), and that a DHCP client "with a Layer 3 image" that
  downloads "an updated Layer 2 image" fails to download its configuration
  (admin guide p.130). The gateway takes the saved configuration to be read
  by the new image line by line, the lines it does not know lost (`ip
  address` and `ip default-gateway` of a switch image, with them the
  management address and the way the gateway reaches the switch); `sim`
  does that. The gateway reads the kind at each new session (`show
  version`), so after the restart it refuses and takes the nodes of the new
  kind, and the state is read over a new session at once. Nothing converts
  the configuration.
- Activate types `boot system flash primary|secondary` in config mode
  (command reference p.173), after `no boot system flash` of the other where
  that is configured, then `write memory`, and reads `show boot-preference`
  back. As it saves, it is refused where the running configuration differs
  from the saved one, and while a reload is scheduled. It bypasses the plan
  and the guard of a Set: `boot system` is not in the grammar, the running
  configuration then holds a line (`boot sys fl sec`, admin guide p.94) that
  is logged as one without a command and counted in
  `icx_gnmi_config_unparsed_lines`. Unless `no_reboot` is set it reboots as
  Reboot does, without a delay. An image of another kind or release than
  the running one needs the acknowledgement its Install needed.
- Verify tells the label the switch runs, and after a restart that followed
  an Activate whether that label is the one it runs. What it knows of an
  activation is lost when the gateway restarts.
- One Install runs per switch (INSTALL_IN_PROGRESS for a second); the copy
  does not hold the session, so Sets and reads go on during it. An Install
  whose client goes away is cut off, which leaves the flash it wrote to
  empty or half written; the switch does not run that flash. For boot code
  that is the boot flash: a copy cut off may leave a switch that does not
  start again, and the error says not to reload it. An Install is refused
  (`FailedPrecondition`) while a reload is scheduled or the switch is
  restarting, and Reboot and Activate while a copy runs; the guard of a Set
  meanwhile is not, and a guard reload that runs cuts the copy off.
- A stack: the model and the label are those of the first unit `show
  version` tells of. PoE firmware for a unit of another model than that one
  is checked against the wrong model; units of several platforms are told
  apart only by the kind of their boot code.

### Taken from the manuals, never seen

- Of ping and traceroute (what an ICX6430 on 08.0.30u prints is in the
  tests of `gnoi`): whether closing the SSH session ends a running probe
  at once; how a TTL that hosts of equal-cost routes answer prints (the
  manual says up to three; a hop line with more than one host is refused
  as output not understood); what traceroute prints for an unreachable
  host; and which kind of probe it sends.

- That the SSH server of 08.0.30 takes `scp -t flash:secondary` as the
  sink of the rcp protocol: a zero byte, then `C0644 size name`, the data
  and a zero byte, each answered with a zero byte, an error as byte 1 or 2
  and a line. The manuals show only the command of the client (`scp` and
  `pscp`, upgrade guide p.30). OpenSSH 9 and later speak SFTP unless given
  `-O`. SCP is enabled unless `ip ssh scp disable` is configured (security
  guide p.100); an Install for a switch whose configuration holds that is
  refused before its file is sent (`FailedPrecondition`).
- When the switch acknowledges the file: "after the copy operation is
  completed at the host, you do not get the command prompt back because the
  switch is synchronizing the image to flash", and `show flash` shows the
  flash "as EMPTY" until then (upgrade guide p.30 for the ICX 6430 and 6450,
  security guide p.101 for FCX and ICX 6610). The client waits for the
  last acknowledgement as long as the install may take (15 minutes; the
  switch gives a flash operation 12 unless `flash-timeout` says more, admin
  guide p.90), for the end of the command 10 seconds more, and then asks
  `show flash` every 5 seconds. How `show flash` prints an empty flash is
  unknown (`sim`: `size = 0, Version:EMPTY`); the gateway takes anything
  but a line with the size copied for "not yet".
- That the size `show flash` prints is the size of the file copied (on the
  ICX6430 capture it is the number `show version` prints as bytes of the
  image), and that the name in parentheses comes from the image, not from
  the copy (the ICX6610 capture shows a path, `ICX6610-FCX/FCXR08030u.bin`,
  and one in lower case). Where it is neither, every Install fails after
  the flash is written, with the name the switch shows.
- That the room for an image is the free space plus the image it replaces.
- What the switch answers a file it refuses (wrong platform, no room). The
  texts of `sim` are borrowed from the errors of a TFTP copy (admin guide
  p.105: "File type check failed", "out of buffer space").
- That messages of the copy ("Load to buffer", "SYNCING IMAGE TO FLASH",
  upgrade guide p.29, shown for TFTP) do not reach the SSH sessions of the
  gateway, where they would break the command in progress.
- That a third SSH connection is taken beside the two sessions (the
  ICX6430 ends a handshake that starts during another one), and that the
  switch takes one SCP copy at a time (security guide p.101).
- That the SSH server takes `scp -t flash:bootrom` and `scp -t
  firmware:stackid:1` as it takes the flash, what it answers a file it
  refuses there, and whether it checks the file at all: a file that is not
  boot code, under the name of one, may be written. `sim` refuses by a
  header of its own.
- That `show flash` tells the new boot code before the reload (upgrade
  guide p.28 says to check it there), in the form `10.1.05T310` for
  `kxz10105.bin`, and that a stack copies boot code to its members ("Boot
  image synchronization" is told of chassis modules, admin guide p.90; the
  manifest upgrade copies it to members, upgrade guide p.36). Where a unit
  never shows it, the Install fails after 15 minutes with what the units
  show.
- That a copy of boot code that is cut off leaves the boot code of before:
  the ICX6430 and ICX6450 "load to buffer" before "SYNCING IMAGE TO FLASH"
  (upgrade guide p.28). `sim` keeps it; a switch may not.
- The output of `show inline power detail` on a stack: read as the
  command reference prints it (p.1224: "On Stack N", then "Firmware",
  "Version", a rule and the version). The ICX6430-C12 prints the version
  with its build (`02.3.9 Build 036`), which is taken for the file
  `…_02.3.9.b036.fw` alone; a version without a build, as the command
  reference prints it (`02.1.0`), is taken for every file whose version
  starts with it (`02.1.0.b004`). That the build of the file name is the
  printed one after a `b` is a guess. Where a switch prints otherwise, no
  PoE firmware is installed (no version is found for the unit) or the
  Install fails after 25 minutes though the unit runs the firmware.
- That the messages of a PoE download ("PoE Info: FW Download on slot
  1...", admin guide p.321, printed in the CLI) do not reach the SSH
  sessions of the gateway, where they would break the command in progress
  for the minutes it takes.
- A stack: "the image is automatically updated across all stack units"
  (upgrade guide p.30), and every unit must hold the same image before the
  stack reloads (p.17). The gateway waits for every unit `show flash` lists
  and copies nothing to a unit itself (`copy flash flash unit-id-pri`,
  stacking guide p.117). How long the units take, and whether a unit that
  lags shows the old image or none, is unknown.
- That `boot system flash secondary` in config mode sets the preference
  and boots nothing (in privileged EXEC it boots at once, admin guide p.93),
  prints nothing, and is what `reload` follows. The ICX 6430 and 6450 take
  one configured preference (p.93); what they answer a second is unknown,
  so the other is removed first.
- That `reload after dd:hh:mm` takes the flash as its last word on the
  ICX 6xxx and boots it; for `reload at` the manual says the default is the
  primary (admin guide p.104), whatever the boot preference. The guard
  reload of a Set names no flash: on a switch that runs its secondary flash
  it may boot the primary.
- What `reload` asks over SSH, and whether it asks a second question for a
  configuration that is not saved (as in "Serial console" above); with
  `force` every question is answered y.
- That an SSH session ends, or stops answering, within 2 minutes of
  `reload`, and that a switch is back within 15.
- `verify md5|sha1|crc32 primary|secondary` (admin guide p.88) would check
  the flash against the image; its output comes after the prompt
  (`device#.........Done`), which the session cannot follow, so it is not
  used. What guards the image is the MAC of SSH and the size `show flash`
  shows.

### On the first switch, in this order

A spare switch with its console attached and logged, the old image kept in
the flash it runs, a TFTP server and the files of the release at hand for
the recovery of the upgrade guide (p.38), and each step with `record`.
From what cannot harm to what can leave the switch dead; nothing below
step 9 before the steps above it hold.

1. Read only: Verify and RebootStatus of gNOI,
   `/hardware-oper/unit/image-file` (the boot-monitor entry and its form),
   `/hardware-oper/boot-preference`, and which firmware file the
   ICX6430-C12 runs: it prints `02.3.9 Build 036`, and table 48 names no
   product for it. On a router image, Ping and
   Traceroute in a VRF and from a source address, against `ping` and
   `traceroute` typed by hand: whether the switch takes the words where
   the gateway types them.
2. Refusals, which type nothing: Install of a name of no kind, of boot
   code and PoE firmware without `x-gnoi-acknowledge`, of boot code of
   another platform, of an image of the other kind and of another release;
   the console shows no line, `show flash` is as it was.
3. The release notes of 08.0.30 ("Software image files"): the boot code
   they name for the model, against `families` in `device/packages.go`.
4. By hand, `scp -O image admin@switch:flash:secondary` to the flash the
   switch does not run: what the console and an open SSH session print,
   when `scp` returns, `show flash` during and after (the empty flash, the
   size, the name).
5. Install of the same image through the gateway, then of one more with
   another label; Verify, and the state.
6. Activate with `no_reboot`: what `boot system flash` prints, `show
   boot-preference`, `show running-config` (the `boot sys` line), `show
   configuration`.
7. Reboot with a delay of two minutes, RebootStatus, CancelReboot; `show
   reload` between.
8. Reboot at once, console attached: the questions, the flash booted, the
   time until the gateway serves again, Verify. Then a change that is not
   saved and Reboot without and with `force`; Activate of the old image and
   Reboot, to end where it started.
   Before it: on a switch whose configuration holds lines the grammar has
   no command for, `write memory`, then `/gateway/saved/differs`, which is
   false only where `show running-config` and `show configuration` print
   those lines alike; were it true, every Reboot would need `force`.
9. An image of an earlier 08.0.xx release with `release` (it keeps the boot
   code): Install, Activate, Reboot, what the console prints at boot, the
   configuration after, Verify; and back.
10. PoE firmware, on a model the table names one for, with nothing that
    matters powered by it: by hand first (`scp -O file
    admin@switch:firmware:stackid:1`), with the console, an SSH session
    and `show inline power detail` watched for as long as it takes; then
    through the gateway. A controller left without firmware is not
    recovered by the gateway.
11. A router image on a model that has one (not an ICX6430), with
    `image-kind`, the saved configuration copied off first and the console
    at hand, since the management address may not survive: Install,
    Activate, Reboot, what the boot prints of the configuration, how the
    gateway reaches the switch after, Verify, the nodes it then takes.
12. Boot code, last: the same version the switch holds, by hand
    (`scp -O kxz10105.bin admin@switch:flash:bootrom`), with the console
    logged and power that will not fail; `show flash` and `show version`
    before any reload; then a reload with the console watched. Only then
    through the gateway (a switch that holds another version than the
    table names, or the same after the boot flash was loaded by hand with
    another), and a reload after it.

## Library

`apply` (with `reach`, `session`, `conf`, `plan`, `fastiron`) is the public
API of a tool that brings a switch to a configuration; `gateway` and `gnmi`
are that of a program that serves switches. `device`, `state`, `gnoi` and
`auth` are public as part of that of `gateway`, which names their types;
`gnsi` is public as the gNSI services, which `gateway` names none of;
`sim` is public as a fake switch to test against. `examples/` holds a
program of each kind that imports no internal package.

- No version is tagged and nothing promises that the API stays.
- `apply` works on the one grammar of the module (`fastiron.Grammar`) and
  opens sessions of its own: it does not take a session the caller holds,
  and `Read` followed by `Apply` logs in twice.
- `apply.Apply` checks the image of the switch, plans, types, reads back
  and saves as `icx-apply` does, and takes back nothing: after an error
  the switch holds the lines it took (`Result.Lines`). A context that ends
  while a line is typed leaves it unknown whether the switch took it.
- `apply.Progress` is told the steps reached, not each line typed.
- Recording the sessions (`record`) is `internal/transcript`: a tool
  outside the module wraps the `Dial` it hands over to record them.
- `reach.Flags` is made for a command line: `Check` takes the names of the
  flags given and words its errors with them. A program without flags fills
  the fields and calls `Open`.
- `gateway.NewSwitch` and `gateway.NewFile` give a target and its gNMI
  server; TLS, authentication, the metrics and the syslog listener of the
  command are not exported, and a program that builds its own gateway
  brings its own (`auth` is public).
- Another Bazel module gets the packages as `@icx_gnmi//apply` and so on
  from a `bazel_dep` on `icx_gnmi`; no version is in a registry, so it names
  a commit (`git_override`). Its `go.mod` requires the Go module without a
  `replace` (a `go.work` may hold one): with one, gazelle builds the Go
  module a second time and fails. One that links `//gnmi`, `//gnoi` or
  `//gateway` repeats the `gazelle_override` tags of `MODULE.bazel`.

## Conformance suite

`icx-conformance` (`internal/conformance`) has run on one switch, the
ICX6430 above (see State).

- The target is read as the manual examples print it, and as the ICX6430
  does: `show version` by its `HW:`, `labeled as` and `SW: Version` lines
  (p.1527), `show interfaces brief` by lines that start with a port and its
  link state (admin guide p.52), which leaves out `mgmt1`. A label with `R`
  after the platform (`FCXR`, `ICX64R`) is taken for a router image and one
  with `S` (`ICX64S`, seen) for a switch image (`fastiron.ImageOf`). The
  checks of a node the grammar marks for the other kind of image
  (`conf.OnImage`, `if-feature switch-image` and `router-image` in the YANG
  module) are not run, "not on this image". The marks: the routing
  protocols, VRFs, `system-max`, static routes, the router id, IPv6
  unicast routing, `management-vrf`, `router-interface`, virtual,
  loopback and tunnel interfaces, and a port's IP addresses, OSPF and DHCP
  relay only on a router image; the global `ip address`, `ip
  default-gateway`, `ip dhcp-client enable` and a VLAN's `management-vlan`
  and `default-gateway` only on a switch image; `ip dhcp-client disable`,
  seen on the ICX6610 only, on a router image. All but what the captures
  show are guesses. A licence the switch lacks shows only as a refused
  line.
- The instance of a node holds values of a lab fragment and of the starting
  configuration. What the switch needs beside it (a VLAN for a virtual
  interface, a VRF with `rd` and address families for `vrf forwarding` and a
  BGP VRF family, `local-as` for a neighbor, an OSPF area and an address for
  an interface's OSPF lines, the access list an interface or an SNMP group
  applies, a tunnel mode, a port in a VLAN that a restricted or critical
  VLAN, a port's restricted or critical VLAN, RA guard or a multicast router
  port names, 802.1W and a port for a VLAN's RSTP settings, the action
  `critical-vlan` for a port's timeout VLAN, SNMPv3 for a group's security
  level, the port in the VLAN of a secure address, room for a second secure
  address, the options before an option in its line) is guessed, but where
  the ICX6430 told; the change of a value makes what the new value needs
  first, and the change check takes the next value where the model
  refuses one (a port's default VLAN that is the global one). A
  prerequisite may change a key of an entry (the version of an SNMP group
  or host for a security level), and the instance follows it. An entry
  that states nothing but its keys once the node's value is gone, and that
  the model refuses so (a host of v3 without its user), goes as a whole
  without it. A default the switch does not print is no value of an instance,
  and a key gets no change check: a new key is another entry.
  A node whose own block line the switch refuses is not run below it. Ports
  come from `-test-ports` only, so `primary-port` gets no second value, and
  no speed is matched to the port's type. The type of an access list and
  other words of a few values come from the lab fragment, fresh or not.
- Exclusions come from `-mgmt-address`, `-mgmt-peer`, the starting
  configuration and `-exclude`, grammar paths the operator names, which act
  as the others: their checks are not run, and a unit that changes one
  stops the run. A route learned from a routing protocol is not seen: where
  no static route or connected subnet reaches the peer, the routing
  protocols and the router id are excluded. Stacking, AAA, the enable
  passwords, `ip ssh`, the DHCP client, `management-vrf`, `interface
  management`, `global-stp`, and a switch image's management address,
  gateways and `management-vlan` are excluded by policy unless `-allow` names
  them, as is every entry of the starting configuration that holds a secret,
  and, whole, a list keyed by a secret the switch prints masked of which it
  holds an entry (`snmp-server community`): a new entry prints as one of its
  own, and the preview counts a change of any as one of the starting
  configuration.
  So are `spanning-tree` (single), `mstp` and `port-security`, which act on
  every VLAN or port, and a port's inline power: a powered device draws
  power without a link (one that boots, or has failed), and a change cuts
  it. A value that names the id of an excluded VLAN (a port's `dual-mode`
  or `voice-vlan`, `ip dhcp snooping vlan`) counts as a change of it.
  A switch image's management VLAN is excluded where its `ip address` is the
  one the session reaches.
- The read-back compares the lines that change and the line before them; a
  line of the starting configuration the switch prints otherwise than the
  renderer shows up again in the checks of nodes added after it. The order
  check orders two new values of a node, not values the switch holds.
- A line whose output stops a plan (see Notes on success) counts against
  both its accept and its output check.
- The guard is renewed before each check by `reload cancel` and `reload
  after`, so the switch runs unguarded between the two lines; it needs the
  running and the saved configuration to be the same. Each `reload after`
  and `reload cancel` is read back with `show reload`, and the run stops
  where that shows otherwise, or prints what the session cannot read. A
  reload the switch shows before the first is taken for one of others,
  which the guard would replace and then cancel: the run does not start.
  The reload check comes first and schedules the guard's reload itself;
  alone (`-select known/reload-after`) it types no configuration. The run
  cancels the guard at its end through a new login: where the switch takes
  none (a change of the users the session outlived), the guard stays.
- After each unit the run records each object of the starting
  configuration, the test ports aside, that the switch prints otherwise,
  with the unit (the report's side effects): a line for a new object can
  change an existing one, as the community above. Where one is excluded,
  the run stops at once, types nothing for it, and leaves the guard reload
  to reboot the switch. Units that change a list of which the starting
  configuration holds an entry with a secret (users, SNMP users) run only
  with `-risky`, and last. `-stop-before` ends a run before a unit;
  `-resume` goes on from there. Each result carries a hash of what its unit
  expects (the starting configuration, the grammar of its nodes, the lines
  of its instances; for a named check the whole grammar): `-skip-held`
  takes the results of units that held in earlier runs with the same hash,
  and `-merge` makes one report of several runs, each check with its
  latest verdict and its run; a check a later run did not run under other
  expectations (the grammar changed) loses its verdict, and the checks the
  grammar no longer has are left out, as are promotions to captured the
  grammar has made since. The hash tells whether a node has a refusal of
  its own (`Admits`) or keeps a line (`Keeps`), not which, and nothing of
  what it fills in (`Fills`): a check a new refusal keeps from running
  keeps its earlier verdict in a merge.
- The restore after each check takes the switch back to the starting
  configuration of the run, so it also undoes a change others make to the
  switch while the run goes on. The switch counts as back only where it
  prints the starting text byte for byte, which proves no block it holds
  unseen gone: the way back then removes the blocks the check opened (see
  the unseen blocks above). Where the plan from what it
  prints does not get it there, as for lines the grammar does not read, the
  run plays the lines it typed since the switch was last back on the model,
  from the start, and types the plan from what the model then holds back
  to the start. Where the switch still keeps an object the starting
  configuration lacks, the removal form of the grammar is wrong: the way
  back then tries other forms (`ladder.go`, `removalforms.go`), "no" and the line as the
  switch prints it (a masked secret as typed, or left out), then the lines
  the check typed for it and their prefixes down to the key, at most 16
  forms after a check, and records the one that works as a change of the
  grammar ("removal form"). It targets only objects the starting
  configuration lacks, outside the exclusions, and types no form whose
  words begin a line of the starting configuration in the same block; a
  form that takes away what the starting configuration holds stops the
  run. A form no prefix or printed line gives (a removal in another
  keyword, a block's removal with an option) is not found. Where a node
  unit changed an object of the starting configuration on its own path and
  the plan back types over it in vain (the ICX6430 keeps NTP `disable`
  where `disable serve` is typed), the way back removes the object's line
  as the switch prints it and plans back, then, where that fails, removes
  the block with a mode of its own around it and plans back, which types
  the block's starting lines again (`retype.go`): at most 4 attempts, the
  block only at or above the unit's path, not one the switch always has,
  and only where its starting lines hold no secret, no excluded object, no
  port but the test ports and no line the grammar does not know; an
  attempt after which more of the starting configuration is missing stops
  the run at once, and one that works is recorded as a change of the
  grammar ("way back"). Only if the text still differs does it stop, the
  guard left to reboot the switch. A
  run on a switch that prints the same configuration in two ways, as after
  a list entry made again, stops there. In the fifth run on the ICX6430
  neither the replay nor the ladder was needed; the removals of the
  blocks a check opened were typed after each check of port authentication,
  and `no authentication` for a block the way back had removed was taken
  without a word each time.
- A node whose line the model refuses or ignores where its instance stands
  (`dot1x auth-filter`, `optical-monitor` on a copper port, `deploy` in a
  pool with the network the switch gave it, the lines `conf.Ignored` marks)
  is not typed, and its checks are not run ("no plan"): what the switch
  answers to such a line, as the model has it, is not checked again.
- A test port may carry configuration: a check on it starts from the port's
  lines, the way back restores them, and a check of a value the port holds
  takes it away and sets it again. Refused as test ports: a port whose link
  is up or unknown, one the starting configuration disables (its link tells
  nothing), one the switch does not list, one a LAG of the starting
  configuration holds, one whose block holds a line the grammar does not
  know, and, without `-allow-session-vlan-ports`, one that a VLAN that
  carries the session lists as tagged or untagged. A port in the default
  VLAN only because no other VLAN has it untagged is not counted as a
  member. Where a test port carries configuration, the LAGs are excluded
  (`-allow /lag` lifts it): a deployed LAG gives its ports the configuration
  of its primary port (L2 guide p.130), and a port taken out of a deployed
  LAG is disabled (p.146), so the way back may not get there; stripping the
  ports first would cut the inline power of a test port that has it, which
  is excluded. The checks take the first test port for a port of their own.
  A check that puts test ports into a VLAN, or enables 802.1X or MAC
  authentication on one, first takes them out of the VLANs other than the
  default one that hold them untagged, as the switch needs. A test port's
  membership counts as part of the test port, not as a change of the VLAN,
  which keeps its other ports, so `-new-only` runs such a check; a VLAN that
  is excluded, as the session's, counts all the same.
- Before a run, the checks it selects are played on `sim` holding the
  starting configuration (`-preview`), and the run prints which objects of
  the starting configuration they change, which test ports, and which new
  objects they make; `-new-only` runs only those that change nothing of
  the starting configuration but the test ports. A unit after which the
  plan from what the fake switch prints does not take it back, or which
  changes an excluded object there, is not run ("its way back fails"): the
  model cannot plan its way back. The units that change the starting
  configuration run after the others, before the unsolicited-output check
  and the `-risky` units, so that a stop at one loses none of the others.
  Both follow the model:
  what the switch does beyond it is not seen; `sim` runs the image the
  switch runs, and prints a secret that keys an entry masked, as the
  switch does. New objects are made all the same, among them a user, SNMP
  hosts, a banner and logging hosts.
- Not built, listed as not run in every report: the syslog text of a change
  (no listener), stacking, provisioning a unit, booting into the saved
  configuration, `write memory`, a wrong enable password, an LACP partner
  and paging. The console prompt, the console login and that `exit` in
  user EXEC logs out are checked over `-serial` only (`known/console-login`,
  `known/console-logout`).
- Over `-serial` the run takes no `-mgmt-peer`, and excludes by policy only
  what decides how the console logs in (AAA, the enable passwords with
  `enable aaa console`, the users), stacking, inline power and `logging
  console`: the addresses, VLANs, routes, `ip ssh`, spanning tree and
  global port security of the switch are changed and restored like any
  other line, so a switch that carries traffic loses it meanwhile. The
  reload guard works as over SSH. `reload-across-sessions`,
  `hostname-elsewhere` and `ssh` are not run; `exit-privileged` runs in
  the one session. `-compare-sim` plays a run over the console to the
  console of the fake switch from logged out, so a run that found the
  console in another state differs at its first lines.
- A recording replays only with the code and settings that made it: a change
  to the grammar, the planner or the lab fragment that changes a typed line
  fails the replay there, and the run is to be recorded again.
- Transcripts mask the enable password and the secret values of the lines
  typed (`radius-server key <<secret>>`); the rest of a lab switch's
  configuration stands as printed. `-compare-sim` plays the sessions of a
  run interleaved by their recorded times and sends every masked secret as
  `masked-secret`, also in the answers it expects. A write is timed before
  it is sent, so two sessions that type within the time a write takes may
  be played the other way round; the recordings under `testdata` open by
  the wall clock, which runs some microseconds a second apart from the
  clock of their events, so sessions opened long apart may be too. A session is compared as
  one text, so output that came after a line typed in the recording and
  before it on the fake switch, such as a greeting late for the login,
  matches. Where a run typed two
  different secrets for one value, the fake switch gets the same one twice
  and answers otherwise there and in what follows from it: a clean run of
  `sim` differs at no line in the default test subset and at 8 in the
  full sweep, all of this kind. Answers that differ only in the numbers of
  an uptime or of the time left of a reload (`Reload will start`) are
  counted apart, since the fake switch boots when the comparison starts and
  plays at another pace than the run was made, and so are those that differ
  only in blank and `!` lines. Played the recording of
  the ICX6430, the fake switch answers as it did but for the table of
  `show interfaces brief`, the refusal of VLAN 5000, an uptime, the time
  left of a reload and the encrypted key (`TestKnownRunOnSim`).
- The tests run the whole sweep against `sim` only with `-full` (`go test
  ./internal/conformance -run TestSimHolds -full`, about 15 seconds); by
  default they run a subset of nodes and every named check.

# Your own relay

Myna connects your devices directly, peer to peer. Some networks block direct connections between two devices: strict
routers, some mobile carriers, networks that only let traffic out. Two devices on such networks find each other but
cannot connect, and Myna says so:

> Your devices cannot reach each other directly: both networks block it. Try them on the same Wi-Fi, or add your own
> relay.

A relay is a server with a public address that passes the encrypted traffic between your devices when the direct path
fails. It cannot read your data or pretend to be one of your devices: the devices run their end-to-end encrypted
connection through it. It can see which devices talk, when and how much. It is optional, used only when the direct path
fails, and it is yours, on a server you control ([myna-relay](https://github.com/ciranda-dev/myna-relay) sets one up).
Myna has no relay of its own and none is set by default.

## Add it

In Settings > Devices, **Add your relay**: its address (`host:port`, an IPv4 address or a name) and its key (the
relay's public key, 64 hex characters). You can also paste both as one `host:port@key`, the format kolo-swarm and
kolo-node use. **Test** checks that the relay answers at that address with that key.

- Add the same relay on each device that cannot connect: they share nothing until they are connected. Once they are,
  Myna keeps the relay the same on all your devices, and **Remove** removes it from all of them.
- A new device that cannot reach the other one while linking has **Add your relay** on the link screen, before or
  during the link.
- From a terminal: `myna relay set HOST:PORT@KEY`, `myna relay test`, `myna relay show`, `myna relay remove`
  (each with `--json`; see [agents.md](agents.md)). Without an account and with Myna closed, they keep the relay on
  that computer, for linking it.

## Run a relay

[myna-relay](https://github.com/ciranda-dev/myna-relay) sets one up on a server with a public IPv4 address, with a
one-line install or Docker, and prints the `host:port@key` line to paste in Myna. It runs kolo-relay. Let only your
devices' keys use it: **Show your devices' keys** in Settings > Devices, or `myna relay show`, lists them. A new
computer needs its key on the list before it links through the relay: its link screen shows the key once you add the
relay there, and `myna relay show` prints it too.

## What a network must allow

Everything Myna sends between devices is UDP (QUIC). A device needs to send UDP out to the network's entry nodes, to
find your other devices, and to your relay's port; the answers come back on the same path, so nothing has to be let in.
A relay can listen on any UDP port, 443 included, which networks that allow HTTP/3 often let out. A network that blocks
all UDP cannot be used, with or without a relay: Myna then says this computer cannot reach the network.

## What Myna says

- **cannot find your other device / is not online**: no lookup found it. It is off, or Myna is closed there.
- **cannot reach each other directly**: Myna finds the other device but no connection works. Right after the other
  device went away its old address stays on the network for up to 20 minutes, so until then Myna says "if it is on
  with Myna open"; past that it is sure, and it also sends a notification. With a relay, the message comes only after
  the relay failed too.
- **cannot reach the network**: this computer gets no answer from the entry nodes, usually because UDP is blocked.

`myna doctor` gives the same messages.

<p align="center">
  <img src="assets/hdhrhop.png" alt="hdhrhop — a golden rabbit with green antenna ears" width="220">
</p>

<h1 align="center">hdhrhop</h1>

<p align="center"><strong>Let your HDHomeRun discovery hop across networks.</strong></p>

<p align="center">
  A lightweight, outbound-only HDHomeRun discovery relay for macOS and ZeroTier.
</p>

> **A big shoutout to [udp-proxy-2020](https://github.com/synfinatic/udp-proxy-2020) by Aaron Turner ([@synfinatic](https://github.com/synfinatic)) and its contributors!** Their approach to capturing and reinjecting UDP discovery packets using libpcap inspired this project and made the initial proof of concept possible. hdhrhop is a focused implementation for HDHomeRun discovery over ZeroTier on macOS, not a general-purpose replacement for udp-proxy-2020.

## Why hdhrhop?

Imagine you're traveling, working remotely or visiting a second home. Your HDHomeRun tuner is sitting on your home network, and your Mac is connected to that network through ZeroTier. You can reach the tuner's IP address, but when you open the native HDHomeRun app, it reports **“No HDHomeRun tuners found.”**

The problem isn't necessarily connectivity. It's discovery.

HDHomeRun clients use IPv4 UDP broadcasts on port **65001** to find tuners. On the tested macOS configuration, those packets went to the local Wi-Fi interface rather than the ZeroTier virtual Ethernet interface. An ordinary managed route to the tuner, a working HTTP connection and even a properly configured router-side broadcast relay were not enough to make automatic discovery work.

You could try changing the macOS route for `255.255.255.255`, but that changes limited-broadcast behavior for the whole system and proved unreliable in testing.

**hdhrhop takes a different approach:** it captures only the Mac's outbound HDHomeRun discovery requests and reinjects them through the correct ZeroTier interface. The original broadcast route stays untouched. Your router relays the discovery onto the tuner's LAN, and the tuner replies directly to the Mac.

It's particularly handy when the native HDHomeRun app is your preferred player or you need a fallback to a self-hosted DVR such as Channels.

## What it does

- Automatically selects the local broadcast interface and the active private ZeroTier network used to reach the specified tuner.
- Captures locally originated IPv4 limited broadcasts on UDP port 65001, only in the outbound direction.
- Checks the discovery frame's type and length before forwarding.
- Rebuilds the Ethernet, IPv4 and UDP headers using the Mac's ZeroTier source address and the overlay subnet's directed broadcast address.
- Preserves the original UDP source port and HDHomeRun payload, including its existing CRC, and recalculates network checksums.
- Provides a preflight mode to check interface and address selection without opening packet handles.
- Runs in the foreground; stop it with Ctrl+C.

### What it does not do

- Change the Mac's routes, firewall rules, DNS configuration or VPN configuration.
- Act as a bidirectional network bridge, generic UDP proxy, DVR or video transcoder.
- Relay traffic from other devices on the local LAN or process mDNS, SSDP, or other UDP ports.
- Proxy discovery replies, control connections or live video.
- Decrypt or bypass DRM, content entitlement restrictions or regional service restrictions.
- Automatically support Tailscale, WireGuard or other Layer 3 VPNs.

The `--tuner` address selects the appropriate route and ZeroTier network. Since the forwarded request is a broadcast, **it is not a filter that restricts discovery to exactly that one tuner**. Other reachable devices may respond. Use your firewall and ZeroTier membership/flow policies to control access.

## How it works

```mermaid
flowchart LR
    A["HDHomeRun app on Mac"] -->|"Local UDP discovery · 65001"| B["hdhrhop"]
    B -->|"Reinject on ZeroTier"| C["Private ZeroTier network"]
    C --> D["Home router<br/>UDP broadcast relay"]
    D -->|"LAN broadcast"| E["HDHomeRun tuner"]
    E -.->|"Unicast UDP discovery replies"| D
    D -.->|"Routed via ZeroTier"| A
    A <-->|"Routed tuner control / HTTP streaming"| E
```

There are two distinct paths:

1. **Discovery:** the Mac's outgoing discovery request is copied onto ZeroTier, using its subnet's directed broadcast address. The home router's broadcast-relay service forwards it onto the LAN/VLAN where the tuner lives.
2. **Playback:** the tuner replies to the original UDP source port on the Mac's ZeroTier address. The app subsequently connects to the tuner using ordinary routed unicast traffic. hdhrhop does not carry the stream itself.

As a result, the Mac must already be able to reach the tuner's private IPv4 address via ZeroTier, and the tuner must have a working return path. This tool solves the missing client-side discovery broadcast, not a broken route.

## Compatibility and status

| Component | Status |
| --- | --- |
| macOS on Intel (x86-64) | Proof of concept tested using the native HDHomeRun app and `hdhomerun_config` |
| macOS on Apple silicon (arm64) | Native build instructions provided; not yet tested |
| ZeroTier private network | Tested |
| OPNsense and its UDP Broadcast Relay plugin | Tested home-router configuration |
| SiliconDust HDHomeRun FLEX 4K | Tested |
| Other HDHomeRun models / router platforms | Not yet validated; may work if their discovery and routing behavior match |
| Linux, Windows, iOS, Android, tvOS | Not supported by this macOS executable |
| Tailscale / other VPNs | Not supported |

The proof of concept successfully discovered the tuner using the CLI and native macOS app, played live TV, and passed repeated stop/start tests. All current testing was on an Intel Mac. The current source retains that tested networking logic; the standalone module packaging has not yet been compiled on a Mac. This is an early community utility, not an officially supported product.

## Prerequisites

On your Mac:

- macOS, the native [HDHomeRun app](https://www.silicondust.com/hdhomerun/) and the [ZeroTier client](https://www.zerotier.com/download/).
- Membership in a private, authorized ZeroTier network with IPv4 addresses and broadcast delivery enabled.
- A managed or otherwise valid route to the private IPv4 address of your tuner, via ZeroTier.
- Administrator access to run the relay with `sudo`, required for packet capture and injection through libpcap and ZeroTier status queries.
- To compile: [Go](https://go.dev/dl/) **1.24 or newer** (use a supported release for your macOS version) and Apple's Xcode Command Line Tools. A C compiler and macOS SDK/libpcap are required because the GoPacket pcap bindings use cgo.
- Optional: SiliconDust's `hdhomerun_config` CLI for testing.

On your home network:

- A ZeroTier-connected router or gateway that can route traffic to the HDHomeRun subnet.
- A compatible broadcast relay that listens on the ZeroTier and tuner-facing Ethernet/VLAN interfaces and preserves the client's source address and UDP source port.
- Firewall rules permitting discovery and the appropriate direct tuner traffic, including return traffic.
- A stable tuner IPv4 address, preferably a DHCP reservation.

You do **not** need to install Homebrew, Docker or a new VPN client other than ZeroTier. No inbound Internet port forwarding to the tuner is required.

## Example network

All IP addresses, subnets, interface names, source ports and console output in the examples below are synthetic illustrations or standard protocol values; they do not depict an actual deployment. Substitute the addresses and interfaces from your environment throughout the guide.

| Device / network | Example |
| --- | --- |
| Mac's current local network | `192.168.88.0/24` |
| Private ZeroTier network | `10.250.0.0/24` |
| Mac's ZeroTier IP | `10.250.0.20` |
| Home router's ZeroTier IP | `10.250.0.1` |
| ZeroTier directed broadcast | `10.250.0.255` |
| Tuner LAN | `192.168.50.0/24` |
| HDHomeRun | `192.168.50.25` |

Avoid overlapping your home LAN, ZeroTier network and the network on which the Mac is traveling.

## Step 1: Configure ZeroTier routing

In your ZeroTier network's managed routes, add a route to the tuner LAN through the ZeroTier IP of the home router, if you don't already have one.

| Destination | Via |
| --- | --- |
| `192.168.50.0/24` | `10.250.0.1` |

A narrower host route to `192.168.50.25/32` can be sufficient if you only need that tuner and your routing design supports it. The Mac must accept the managed route, if managed routes are used.

Authorize both the Mac and router on the private network. Ensure ZeroTier broadcast delivery and flow rules permit the relevant discovery traffic, and ensure the router forwards traffic between the overlay and the tuner LAN. The tuner must be able to return traffic to the Mac's ZeroTier subnet via its LAN gateway or an appropriate route.

See ZeroTier's [routing to physical networks guide](https://docs.zerotier.com/route-between-phys-and-virt/) for background. The discovery solution here uses routing plus a scoped broadcast relay, not a full Layer 2 bridge.

### Verify basic connectivity

From your Mac while connected to ZeroTier:

```sh
route -n get 192.168.50.25
route -n get 255.255.255.255
sudo zerotier-cli listnetworks
```

The tuner route should point to a ZeroTier interface (for illustration, `feth1234` on macOS). The limited-broadcast route should still point to your normal local interface, often `en0`. Actual names vary; hdhrhop detects them automatically.

Next, test tuner reachability:

```sh
curl --connect-timeout 5 -sS -o /dev/null \
  -w 'HTTP %{http_code}\n' \
  http://192.168.50.25/discover.json
```

An HTTP 200 confirms the tuner is reachable via HTTP. If available, test unicast discovery separately:

```sh
hdhomerun_config discover 192.168.50.25
```

If either test fails, resolve routing, access rules or tuner reachability before troubleshooting hdhrhop. If the route to the tuner already uses the Mac's normal LAN, use the native app directly; the relay is unnecessary in that situation.

## Step 2: Configure the home router (OPNsense example)

This project was tested with OPNsense acting as the home ZeroTier gateway and running the `os-udpbroadcastrelay` plugin. The equivalent configuration should be possible with other routers, but those have not been validated.

### Assign the ZeroTier interface

1. Confirm ZeroTier is up and connected on OPNsense. If it is not already installed, see **System > Firmware > Plugins** for the ZeroTier plugin.
2. Navigate to **Interfaces > Assignments**.
3. Assign the device corresponding to the active ZeroTier network. If an existing assignment is marked **missing**, correct it to reference the actual live ZeroTier interface rather than creating duplicate assignments.
4. Do not manually overwrite the ZeroTier-managed IP addressing. Ensure the assigned firewall interface is operational and does not have inappropriate private-network blocking enabled for this trusted overlay.

From an OPNsense shell, you can check:

```sh
ifconfig
route -n get 192.168.50.25
route -n get 10.250.0.20
```

The route to the tuner should use its local LAN/VLAN interface, and the route to the Mac's overlay IP should use the live ZeroTier interface.

### Set up UDP Broadcast Relay

Install the **os-udpbroadcastrelay** plugin under **System > Firmware > Plugins**, then open **Services > UDP Broadcast Relay**.

Create or edit the HDHomeRun relay instance:

| Setting | Value |
| --- | --- |
| Enabled | Yes |
| Interfaces | The assigned ZeroTier interface **and** the LAN/VLAN where the HDHomeRun is connected |
| Listen port | `65001` |
| ID | An unused relay ID (for example, `1`) |
| Multicast address | Leave blank |
| Source address | Leave blank (preserve the original client's ZeroTier address and source port) |
| Description | `HDHomeRun discovery across LAN and ZeroTier` |

If you already have an HDHomeRun UDP Broadcast Relay across multiple trusted VLANs, add the ZeroTier interface to that same instance rather than introducing a second overlapping relay for the same purpose. Keep only interfaces where discovery is intentionally available. Be cautious about including guest or isolated VLANs.

Save and apply, then verify the relay process actually started:

```sh
ps axww | grep '[u]dpbroadcastrelay'
```

Look for the listener using port 65001 with both the actual ZeroTier device and the tuner-side interface in its `--dev` arguments.

> If the listener disappears after adding ZeroTier, inspect **Interfaces > Assignments** and make sure the assigned device still exists. A stale or missing device name can prevent the listener from starting. Do not keep an invalid interface in a working cross-VLAN relay.

The [UDP Broadcast Relay project](https://github.com/marjohn56/udpbroadcastrelay) describes the underlying service; the OPNsense plugin wraps its configuration.

### Firewall aliases (recommended)

Use narrowly scoped aliases instead of granting all ZeroTier members full access to your LAN. In **Firewall > Aliases**, create or reuse:

| Alias | Type | Example contents |
| --- | --- | --- |
| `HDHR_Tuner` | Host(s) | `192.168.50.25` |
| `HDHR_Allowed_Clients` | Host(s) | `10.250.0.20` (add only authorized ZeroTier clients) |
| `HDHR_Discovery_Broadcast` | Host(s) | `10.250.0.255`, `255.255.255.255` |
| `HDHR_TCP_Ports` | Port(s) | `80`, `5004`, `65001` |

Include the actual ZeroTier directed broadcast for **your** prefix. A `/16` network such as `10.250.0.0/16` has directed broadcast `10.250.255.255`, not `10.250.0.255`.

The limited broadcast address is included for compatibility with clients sending that form on ZeroTier; hdhrhop itself uses the calculated directed broadcast. These are broadcast addresses, not multicast group addresses.

### ZeroTier interface firewall rules

Open **Firewall > Rules > ZeroTier** (use the interface name assigned on your router). Add the following IPv4 **Pass**, inbound, quick rules if equivalent rules do not already exist. Place them before matching deny rules, use the default routing gateway, and enable logging while testing.

| Rule | Protocol | Source | Source port | Destination | Destination port |
| --- | --- | --- | --- | --- | --- |
| Allow HDHomeRun discovery broadcasts | UDP | `HDHR_Allowed_Clients` | any | `HDHR_Discovery_Broadcast` | `65001` |
| Allow direct HDHomeRun discovery | UDP | `HDHR_Allowed_Clients` | any | `HDHR_Tuner` | `65001` |
| Allow HDHomeRun metadata, HTTP streaming and tuner control | TCP | `HDHR_Allowed_Clients` | any | `HDHR_Tuner` | `HDHR_TCP_Ports` |

Suggested discovery rule description:

> Allow inbound HDHomeRun UDP/65001 broadcasts from authorized ZeroTier clients; macOS hdhrhop copies limited-broadcast discovery onto the ZeroTier directed broadcast without modifying system routes.

A rule allowing ZeroTier clients access to **LAN net** does not necessarily match the ZeroTier broadcast destination. Without an applicable rule, discovery packets may reach the gateway interface but be blocked before the relay can forward them.

Normal stateful rules permit replies belonging to existing unicast flows. A broadcast request relayed onto another interface may not create the same state as the tuner's subsequent unicast reply.

If discovery requests reach the tuner but replies are blocked, inspect **Firewall > Log Files > Live View**. On the tuner's LAN/VLAN interface, an explicit, narrowly scoped inbound pass rule may be necessary:

| Protocol | Source | Source port | Destination | Destination port |
| --- | --- | --- | --- | --- |
| IPv4 UDP | `HDHR_Tuner` | `65001` | `HDHR_Allowed_Clients` | any (client discovery source ports are ephemeral) |

Apply this only if existing LAN policies do not already permit the replies. Validate it against packet captures. If a different playback mode requires additional server-to-client UDP ports or a DVR uses other ports, diagnose that flow separately and permit only what's required. Do not leave general any-to-any test rules in place.

These rules assume a routed overlay with end-to-end client addressing. Do not NAT or spoof the broadcast source to the gateway: the tuner should answer the Mac's ZeroTier IP and original ephemeral UDP port. If an existing network uses NAT for ordinary unicast connections, verify its behavior with the broadcast and return paths before relying on it.

See [OPNsense firewall rules documentation](https://docs.opnsense.org/manual/firewall.html) for stateful filtering and rule precedence.

## Step 3: Compile on macOS

The repository includes [hdhrhop.go](hdhrhop.go), the complete Go source, and a starter [go.mod](go.mod) for a standalone build. The GoPacket dependency is pinned to v1.5.0, the version used by udp-proxy-2020 v0.1.4 during the original proof of concept.

### Install build tools

If not already installed:

1. Install the appropriate Intel or Apple silicon Go package from [go.dev/dl](https://go.dev/dl/).
2. Install Apple's Command Line Tools:

```sh
xcode-select --install
```

Verify the tools are available:

```sh
go version
go env GOOS GOARCH CGO_ENABLED
xcode-select -p
clang --version
```

### Build the executable

Download or clone the hdhrhop repository, then open a terminal in its root directory (where `hdhrhop.go` and `go.mod` reside).

```sh
go mod tidy
go mod verify
CGO_ENABLED=1 go build -trimpath -o hdhrhop ./hdhrhop.go
```

The first command resolves dependencies and creates or updates `go.sum`; retain the resulting `go.mod` and `go.sum` in your local source tree. The native build automatically targets the architecture of your installed Go toolchain. Build natively on the Mac you intend to use.

If you prefer to specify the architecture explicitly, run **only the command matching your Mac**:

**Intel Mac:**

```sh
GOOS=darwin GOARCH=amd64 CGO_ENABLED=1 \
  go build -trimpath -o hdhrhop ./hdhrhop.go
```

**Apple silicon Mac:**

```sh
GOOS=darwin GOARCH=arm64 CGO_ENABLED=1 \
  go build -trimpath -o hdhrhop ./hdhrhop.go
```

The latter expects native Apple silicon Go and Xcode build tools. Cross-compiling cgo/libpcap from another operating system is not covered by this guide.

Verify the executable:

```sh
file ./hdhrhop
./hdhrhop --help
```

The file should be a Mach-O executable for the expected architecture. Compile as your normal user, not with sudo.

<details>
<summary>Previously tested build method using udp-proxy-2020 v0.1.4</summary>

If you want to reproduce the original build workflow, you can copy hdhrhop.go into the upstream v0.1.4 checkout and reuse its module dependencies:

```sh
git clone --branch v0.1.4 --depth 1 \
  https://github.com/synfinatic/udp-proxy-2020.git

# Run this from the directory containing your hdhrhop.go.
cp hdhrhop.go udp-proxy-2020/
cd udp-proxy-2020
GOOS=darwin CGO_ENABLED=1 go build -trimpath -o hdhrhop ./hdhrhop.go
```

If you already have the upstream source archive, simply place hdhrhop.go at its root and run the same build command there. There is no need to compile or run udp-proxy-2020 itself. This was the original successful Intel macOS build method. The standalone module is provided so new users need not clone that entire project.

</details>

## Step 4: Run hdhrhop

Connect your Mac to ZeroTier, preferably while on a network other than the tuner's LAN.

### Preflight

```sh
sudo ./hdhrhop --tuner 192.168.50.25 --check
```

This verifies the selected interfaces and ZeroTier network/address. It does not open packet handles, transmit discovery, verify tuner responses or change routes.

Example output (timestamps and interface names omitted or illustrative):

```text
[hdhrhop] Tuner route: 192.168.50.25 via feth1234
[hdhrhop] Local broadcast interface: en0
[hdhrhop] ZeroTier source: 10.250.0.20, directed broadcast: 10.250.0.255
[hdhrhop] Capture filter: ip and udp and dst host 255.255.255.255 and dst port 65001 and (src host 192.168.88.40)
[hdhrhop] Only outbound HDHomeRun discovery is relayed; no reverse bridging or routing changes
[hdhrhop] Preflight complete; no packet handles were opened
```

### Start the relay

```sh
sudo ./hdhrhop --tuner 192.168.50.25
```

Keep this terminal running. Launch the native HDHomeRun app, or hit **Retry** if it is already open. If prompted by macOS, allow the HDHomeRun app local network access under **System Settings > Privacy & Security > Local Network** (where available).

On a second terminal, you can test broadcast discovery:

```sh
hdhomerun_config discover -4
```

A successful request should appear in the relay log, for example:

```text
[hdhrhop] Listening for local HDHomeRun discovery on en0; Ctrl+C to stop
[hdhrhop] Forwarded discovery 10.250.0.20:54000 -> 10.250.0.255:65001 via feth1234 (original source 192.168.88.40)
```

The tuner should now appear in the app. Select a channel and confirm live TV playback.

Press **Ctrl+C** in the relay terminal when you are done. No routing changes, background services or cleanup scripts are required. An existing playback session may continue because its traffic is routed directly, but a fresh app discovery may require restarting hdhrhop.

### Command-line options

| Option | Description |
| --- | --- |
| `--tuner <private IPv4>` | Required. Selects the route to the remote tuner. |
| `--check` | Print the detected interfaces, source address and capture filter without opening packet handles. |
| `--zt-cli <path>` | Optional. Override automatic `zerotier-cli` detection. |
| `--help` | Display usage. |

If `zerotier-cli` cannot be found, locate its executable and pass the actual path with `--zt-cli`. The relay checks the common installation paths automatically.

### Traveling between networks

If you switch Wi-Fi, join a phone hotspot, reconnect ZeroTier or otherwise change interfaces or IP addresses, stop and restart hdhrhop. It checks the selected addresses, MAC addresses, interfaces and route interface before relaying each matching request and exits on a detected change. It does not continuously monitor every route or recover automatically after a network transition.

## Troubleshooting

Start with the simplest tests and progress through the discovery path. In the following commands, substitute your actual interfaces, IPs and network prefixes.

| Symptom | Check |
| --- | --- |
| `curl .../discover.json` fails | Managed route, ZeroTier authorization, routing, return path and TCP/80 policy. |
| `--check` cannot identify an active private ZeroTier network | Tuner route, `sudo zerotier-cli -j listnetworks`, network status, assigned IP/mask, active interface, and private-network/broadcast settings. |
| hdhrhop reports the same local broadcast and tuner interface | Relay may be unnecessary on the local LAN, or the ZeroTier route to the tuner may be absent. Do not change the global broadcast route. |
| Permission or libpcap errors | Run the executable with sudo; verify local BPF access, supported Ethernet-like interfaces and native build tools. |
| CLI unicast discovery works, but automatic discovery fails | Test the directed broadcast and confirm hdhrhop is running when the client sends a discovery request. |
| hdhrhop logs forwarded requests, but no devices are found | Check ZeroTier flow rules, router's assigned interface, broadcast firewall rule, relay process, tuner-facing request and UDP return traffic. |
| CLI discovers the tuner but the app does not | Check Local Network permission, quit and reopen the app, confirm that it actually sends outbound IPv4 limited broadcasts and verify its discovery replies. |
| Tuner is found but playback fails or stutters | Investigate the direct streaming/control path, firewall, available uplink bandwidth, VPN relaying, jitter, packet loss, RF signal and channel compatibility. Discovery alone cannot fix these. |
| Discovery stops after changing networks | Stop hdhrhop, reconnect ZeroTier and run the preflight again before restarting it. |
| Build reports missing pcap symbols or headers | Confirm Xcode Command Line Tools and macOS SDK, a native Go toolchain, and `CGO_ENABLED=1`. |

### Follow the packets

On the Mac, with hdhrhop running and application discovery triggered:

```sh
sudo tcpdump -ni en0 'udp port 65001'
sudo tcpdump -ni feth1234 'udp port 65001'
```

Run those in separate terminals. The expected progression is:

1. Local interface: a request from the Mac's local IPv4 address to `255.255.255.255:65001`.
2. ZeroTier interface: a corresponding request from the Mac's overlay IP to the ZeroTier subnet's directed broadcast, preserving the source port.
3. Home router ZeroTier interface: the forwarded request arrives.
4. Tuner-facing LAN: the router broadcasts the request. Its source should still be the Mac's ZeroTier IP and port.
5. Home router and Mac ZeroTier interfaces: a unicast reply from the HDHomeRun on UDP source port 65001 to the original UDP source port on the Mac.

For example, on OPNsense:

```sh
tcpdump -ni <zerotier-device> 'udp port 65001'
tcpdump -ni <tuner-lan-device> 'udp port 65001'
```

Replace the angle-bracket placeholders with live interface names before running the commands. If the packet stops at the router, inspect **Firewall > Log Files > Live View** filtered to UDP/65001 and the relevant client IP. Confirm the UDP Broadcast Relay process is present.

If you have the test CLI and want to validate the router-side relay without hdhrhop, try explicitly targeting the ZeroTier directed broadcast:

```sh
hdhomerun_config discover 10.250.0.255
```

This is a useful diagnostic, not a substitute for automatic discovery in the app. If this fails, check the firewall rule for the overlay subnet’s directed broadcast.

## Security considerations

hdhrhop is deliberately limited to outbound local HDHomeRun IPv4 discovery. It rewrites the relevant headers for the selected private ZeroTier network and never installs, removes or modifies routes or firewall settings.

However, packet capture and injection require root access. Review the source before running it, use a trusted Go toolchain and dependencies, and run it only on networks and equipment you are authorized to access. Retain restrictive ZeroTier membership and firewall policies. Do not open tuner services to the public Internet.

Discovery validates the frame type and length, not the authenticity of the payload. This utility is not an authentication, encryption or access-control mechanism. The tuner may return information to authorized clients according to its own protocol and the network policy. Any other clients or tuners reachable by a broadcast may also participate.

Never share unredacted logs or captures containing ZeroTier network or node identifiers, private or public addresses, MAC addresses, hostnames, usernames, personal file paths, tuner device IDs, device authorization values, authentication tokens, exact timestamps or other identifying information. Use synthetic examples in public bug reports. Do not commit local environment files, configuration exports, packet captures, log files or locally compiled executables.

## Contributing and reporting issues

Feedback, testing and improvements are welcome. Helpful information includes:

- macOS version and architecture (Intel or Apple silicon).
- Go and ZeroTier versions.
- HDHomeRun model and firmware version.
- Home router and broadcast-relay configuration, including relevant interface and firewall information.
- Sanitized output from `--check`, and whether unicast discovery, directed-broadcast discovery and app playback succeed independently.
- Sanitized packet-capture summaries showing where discovery stops.

Please keep proposed changes focused on the discovery problem and avoid system-wide routing changes.

## Credits and third-party notices

Special thanks again to [udp-proxy-2020](https://github.com/synfinatic/udp-proxy-2020), its author Aaron Turner and contributors for the libpcap-based UDP relay inspiration.

- [GoPacket](https://github.com/gopacket/gopacket) for packet parsing, serialization and pcap bindings.
- [UDP Broadcast Relay](https://github.com/marjohn56/udpbroadcastrelay) and [OPNsense](https://opnsense.org/) for the tested home-network side of the solution.
- [ZeroTier](https://www.zerotier.com/) for the private virtual Ethernet network.
- [SiliconDust](https://www.silicondust.com/) for HDHomeRun network tuners.

## License

The original project materials are released under the [MIT License](LICENSE), to the extent applicable rights exist. See [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) for upstream attribution and separate license information. Third-party licenses continue to apply to their respective code and dependencies. The project mascot was created with AI-assisted image generation.

## Disclaimer

**hdhrhop is an independent community project.** I am in no way affiliated with, employed by, sponsored by, endorsed by, or acting on behalf of ZeroTier, Inc. or SiliconDust, the maker of HDHomeRun. This is not an official product of either company. ZeroTier, HDHomeRun, and other trademarks belong to their respective owners. The original rabbit artwork is a project mascot; its colors are inspired by the two technologies and do not imply any official relationship.

This utility is provided as-is, without warranties or guarantees of functionality, compatibility, security, or availability. Use it at your own risk, with equipment and networks you are authorized to access. It does not bypass DRM, service access restrictions or licensing requirements.

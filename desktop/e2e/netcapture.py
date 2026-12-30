#!/usr/bin/env python3
"""Runs a command in a network of its own and lists every packet it sends to
anything but loopback (REL1-AC20):

    python3 -I e2e/netcapture.py -- COMMAND [ARG...]

The network holds loopback and one dummy interface that takes the default
route, so a connection, a name lookup or a datagram to any address leaves on
that interface and is recorded, and none reaches a real network. Without root
this needs unprivileged user namespaces; where the system restricts them, run
it with sudo and it drops to the calling account for the command. Exit status:
1 for an outside packet or incomplete capture, else the command's.
"""
import ipaddress
import os
import socket
import struct
import subprocess
import sys
import threading

INNER = "--inner"
PROBE_ADDRESS = "203.0.113.1"  # TEST-NET-3: nothing of the app uses it
# Linux packet(7), default TPACKET_V1. Python does not expose both constants.
SOL_PACKET, PACKET_STATISTICS = 263, 6
DRAIN_SECONDS = 2
ETH_P_ALL = 0x0003
ETH_P_IP, ETH_P_IPV6 = 0x0800, 0x86DD
# What the kernel itself sends when an interface comes up: neighbour discovery
# and multicast membership.
ICMPV6, ICMPV6_KERNEL = 58, range(130, 144)


def ip(*args):
    subprocess.run(["ip", *args], check=True)


def make_network():
    ip("link", "set", "lo", "up")
    ip("link", "add", "capture0", "type", "dummy")
    ip("addr", "add", "10.255.255.1/24", "dev", "capture0")
    ip("-6", "addr", "add", "fd00:7a::1/64", "dev", "capture0", "nodad")
    ip("link", "set", "capture0", "up")
    ip("route", "add", "default", "dev", "capture0")
    ip("-6", "route", "add", "default", "dev", "capture0")


def transport(protocol, data):
    name = {6: "tcp", 17: "udp", 1: "icmp", 2: "igmp", ICMPV6: "icmpv6"}.get(protocol, str(protocol))
    if protocol in (6, 17) and len(data) >= 4:
        return name, struct.unpack("!H", data[2:4])[0]
    return name, None


def parse(ethertype, packet):
    """Returns (destination address, protocol, destination port) or None."""
    if ethertype == ETH_P_IP and len(packet) >= 20:
        header = (packet[0] & 0x0F) * 4
        address = ipaddress.ip_address(packet[16:20])
        return (address, *transport(packet[9], packet[header:]))
    if ethertype == ETH_P_IPV6 and len(packet) >= 40:
        protocol, payload = packet[6], packet[40:]
        if protocol == 0 and len(payload) >= 8:  # hop-by-hop options, before MLD
            protocol, payload = payload[0], payload[(payload[1] + 1) * 8:]
        if protocol == ICMPV6 and payload and payload[0] in ICMPV6_KERNEL:
            return None
        return (ipaddress.ip_address(packet[24:40]), *transport(protocol, payload))
    return None


def outside(interface, address, port):
    # A name server on a loopback address would answer on lo: a lookup counts.
    return interface != "lo" or port == 53 or not address.is_loopback


class Capture:
    def __init__(self):
        self.socket = socket.socket(socket.AF_PACKET, socket.SOCK_DGRAM, socket.htons(ETH_P_ALL))
        self.socket.setsockopt(socket.SOL_SOCKET, socket.SO_RCVBUF, 16 * 1024 * 1024)
        self.socket.settimeout(0.2)
        self.packets = []
        self.seen = 0
        self.stopping = threading.Event()
        self.failure = None
        self.thread = threading.Thread(target=self.run, daemon=True)
        self.thread.start()

    def run(self):
        try:
            self.receive()
        except BaseException as error:
            self.failure = error
            self.stopping.set()

    def receive(self):
        while True:
            try:
                data, (interface, ethertype, *_) = self.socket.recvfrom(65535)
            except socket.timeout:
                if self.stopping.is_set():
                    return
                continue
            found = parse(ethertype, data)
            if found is None:
                continue
            self.seen += 1
            if outside(interface, found[0], found[2]):
                self.packets.append((interface, str(found[0]), found[1], found[2]))

    def stop(self):
        self.stopping.set()
        try:
            # Drain queued traffic until the first idle read. Continuous traffic
            # means we cannot certify a complete capture within the deadline.
            self.thread.join(DRAIN_SECONDS)
            if self.thread.is_alive():
                sys.exit("netcapture: capture did not drain before the deadline")
            if self.failure is not None:
                sys.exit(f"netcapture: capture failed: {self.failure}")
            try:
                stats = self.socket.getsockopt(SOL_PACKET, PACKET_STATISTICS, 8)
                _, dropped = struct.unpack("=II", stats)
            except (OSError, struct.error) as error:
                sys.exit(f"netcapture: cannot verify packet statistics: {error}")
            if dropped:
                sys.exit(f"netcapture: kernel dropped {dropped} packets")
            return self.packets
        finally:
            self.socket.close()


def probe(capture):
    """An empty record means something only if the capture records a connection."""
    with socket.socket() as s:
        s.settimeout(0.5)
        s.connect_ex((PROBE_ADDRESS, 443))
    wanted = lambda: any(p[1] == PROBE_ADDRESS for p in capture.packets)
    for _ in range(50):
        if wanted():
            break
        capture.stopping.wait(0.1)
    if not wanted():
        sys.exit("netcapture: the probe connection was not recorded, so the capture proves nothing")
    capture.packets[:] = [p for p in capture.packets if p[1] != PROBE_ADDRESS]


def drop(uid, gid, under_sudo):
    if under_sudo:
        return ["setpriv", f"--reuid={uid}", f"--regid={gid}", "--init-groups", "--"]
    # Chromium refuses to run as the root of a namespace.
    return ["unshare", "--user", f"--map-user={uid}", f"--map-group={gid}", "--"]


def inner(uid, gid, under_sudo, command):
    make_network()
    capture = Capture()
    try:
        probe(capture)
        status = subprocess.run(drop(int(uid), int(gid), under_sudo == "sudo") + command).returncode
        capture.stopping.wait(1)  # packets still on their way
    finally:
        packets = capture.stop()
    for packet in sorted(set(packets)):
        print("netcapture: outside loopback: interface=%s address=%s %s port=%s" % packet)
    print(f"netcapture: {len(packets)} packets outside loopback, {capture.seen} seen, command exit {status}")
    return 1 if packets else status


def main(argv):
    if argv[:1] == [INNER]:
        return inner(argv[1], argv[2], argv[3], argv[4:])
    if argv[:1] != ["--"] or len(argv) < 2:
        sys.exit("usage: python3 -I netcapture.py -- COMMAND [ARG...]")
    under_sudo = os.geteuid() == 0
    uid = os.environ.get("SUDO_UID", str(os.getuid())) if under_sudo else str(os.getuid())
    gid = os.environ.get("SUDO_GID", str(os.getgid())) if under_sudo else str(os.getgid())
    namespaces = ["--net"] if under_sudo else ["--net", "--user", "--map-root-user"]
    again = [sys.executable, "-I", os.path.abspath(__file__), INNER, uid, gid, "sudo" if under_sudo else "userns"]
    return subprocess.run(["unshare", *namespaces, "--", *again, *argv[1:]]).returncode


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))

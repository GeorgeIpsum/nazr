#!/usr/bin/env python3
"""Decode the capture files in this directory, without nazr.

For every <name>.hello.hex it prints JA4 and the JA3 hash, and for every
<name>.h2.hex the HTTP/2 SETTINGS, WINDOW_UPDATE, PRIORITY frames and
pseudo-header order as an Akamai-format string. The expected values in
expected.json were produced by this script, so the Go tests compare nazr's
parsers with a second implementation that shares no code with them. It is
not a third-party tool; see README.md for checking the TLS values with
tshark.

    python3 decode.py            # print a table
    python3 decode.py --json     # print expected.json
"""

import hashlib
import json
import pathlib
import struct
import sys

HERE = pathlib.Path(__file__).parent
PREFACE = b"PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n"
# RFC 7541 appendix A: the static table entries whose names are pseudo-headers.
STATIC_PSEUDO = {1: ":authority", 2: ":method", 3: ":method", 4: ":path", 5: ":path", 6: ":scheme", 7: ":scheme"}
STATIC_SIZE = 61


def read_hex(path):
    return bytes.fromhex("".join(path.read_text().split()))


def grease(v):
    return v & 0x0F0F == 0x0A0A


def u16s(b):
    return [struct.unpack_from(">H", b, i)[0] for i in range(0, len(b) - 1, 2)]


def client_hello(raw):
    """Reassemble the handshake message from TLS records and pick out the fields."""
    hs, off = b"", 0
    while off < len(raw):
        typ, _, n = struct.unpack_from(">BHH", raw, off)
        assert typ == 0x16, "not a handshake record"
        hs += raw[off + 5 : off + 5 + n]
        off += 5 + n
    assert hs[0] == 1, "not a ClientHello"
    body = hs[4 : 4 + int.from_bytes(hs[1:4], "big")]
    p = 0
    legacy = struct.unpack_from(">H", body, p)[0]
    p += 2 + 32
    p += 1 + body[p]  # session id
    n = struct.unpack_from(">H", body, p)[0]
    ciphers = u16s(body[p + 2 : p + 2 + n])
    p += 2 + n
    p += 1 + body[p]  # compression methods
    out = {"legacy": legacy, "ciphers": ciphers, "exts": [], "sni": False, "alpn": [],
           "sigs": [], "groups": [], "points": [], "versions": []}
    if p >= len(body):
        return out
    end = p + 2 + struct.unpack_from(">H", body, p)[0]
    p += 2
    while p < end:
        typ, n = struct.unpack_from(">HH", body, p)
        data = body[p + 4 : p + 4 + n]
        p += 4 + n
        out["exts"].append(typ)
        if typ == 0x0000:
            out["sni"] = True
        elif typ == 0x0010:
            q = 2
            while q < len(data):
                out["alpn"].append(data[q + 1 : q + 1 + data[q]].decode("latin-1"))
                q += 1 + data[q]
        elif typ == 0x000D:
            out["sigs"] = u16s(data[2:])
        elif typ == 0x000A:
            out["groups"] = u16s(data[2:])
        elif typ == 0x000B:
            out["points"] = list(data[1:])
        elif typ == 0x002B:
            out["versions"] = u16s(data[1:])
    return out


def ja4(ch):
    versions = [v for v in ch["versions"] if not grease(v)]
    ver = {0x0304: "13", 0x0303: "12", 0x0302: "11", 0x0301: "10"}[max(versions) if versions else ch["legacy"]]
    ciphers = [c for c in ch["ciphers"] if not grease(c)]
    exts = [e for e in ch["exts"] if not grease(e)]
    alpn = "00"
    if ch["alpn"]:
        first = ch["alpn"][0]
        alpn = first[0] + first[-1]
        assert alpn.isalnum(), "non-alphanumeric ALPN is not handled here"
    a = "t%s%s%02d%02d%s" % (ver, "d" if ch["sni"] else "i", min(len(ciphers), 99), min(len(exts), 99), alpn)

    def h(s):
        return hashlib.sha256(s.encode()).hexdigest()[:12] if s else "0" * 12

    b = ",".join("%04x" % c for c in sorted(ciphers))
    c = ",".join("%04x" % e for e in sorted(e for e in exts if e not in (0x0000, 0x0010)))
    sigs = ",".join("%04x" % s for s in ch["sigs"] if not grease(s))
    if sigs:
        c += "_" + sigs
    return a + "_" + h(b) + "_" + h(c)


def ja3_hash(ch):
    def dec(vals):
        return "-".join(str(v) for v in vals if not grease(v))

    s = ",".join([str(ch["legacy"]), dec(ch["ciphers"]), dec(ch["exts"]), dec(ch["groups"]),
                  "-".join(str(p) for p in ch["points"])])
    return hashlib.md5(s.encode()).hexdigest()


def hpack_int(b, p, prefix):
    mask = (1 << prefix) - 1
    v = b[p] & mask
    p += 1
    if v == mask:
        shift = 0
        while True:
            v += (b[p] & 0x7F) << shift
            shift += 7
            p += 1
            if not b[p - 1] & 0x80:
                break
    return v, p


def hpack_string(b, p):
    """Returns the raw string and whether it is Huffman coded: values are only skipped."""
    huffman = bool(b[p] & 0x80)
    n, p = hpack_int(b, p, 7)
    return b[p : p + n], huffman, p + n


def pseudo_order(block):
    """Names of the pseudo-headers of one header block, in wire order.

    Regular fields are skipped, so no Huffman table is needed: clients take
    pseudo-header names from the static table."""
    dynamic, order, p = [], [], 0  # dynamic holds names, newest first

    def name_of(index):
        if index <= STATIC_SIZE:
            return STATIC_PSEUDO.get(index, "regular")
        return dynamic[index - STATIC_SIZE - 1]

    while p < len(block):
        first = block[p]
        if first & 0x80:  # indexed field
            index, p = hpack_int(block, p, 7)
            name = name_of(index)
        elif first & 0xE0 == 0x20:  # dynamic table size update
            _, p = hpack_int(block, p, 5)
            continue
        else:
            incremental = first & 0xC0 == 0x40
            index, p = hpack_int(block, p, 6 if incremental else 4)
            if index:
                name = name_of(index)
            else:
                raw, huffman, p = hpack_string(block, p)
                assert huffman or not raw.startswith(b":"), "literal pseudo-header name"
                name = "regular"
            _, _, p = hpack_string(block, p)
            if incremental:
                dynamic.insert(0, name)
        if name.startswith(":"):
            order.append(name)
    return order


def akamai(raw):
    assert raw.startswith(PREFACE), "no client preface"
    p, settings, window, priorities, block = len(PREFACE), None, 0, [], None
    while p < len(raw):
        n = int.from_bytes(raw[p : p + 3], "big")
        typ, flags = raw[p + 3], raw[p + 4]
        stream = struct.unpack_from(">I", raw, p + 5)[0] & 0x7FFFFFFF
        payload = raw[p + 9 : p + 9 + n]
        p += 9 + n
        if typ == 0x4 and not flags & 0x1 and settings is None:
            settings = ["%d:%d" % struct.unpack_from(">HI", payload, i) for i in range(0, n, 6)]
        elif typ == 0x8 and stream == 0 and not window:
            window = struct.unpack_from(">I", payload)[0] & 0x7FFFFFFF
        elif typ == 0x2:
            dep, weight = struct.unpack(">IB", payload)
            priorities.append("%d:%d:%d:%d" % (stream, dep >> 31, dep & 0x7FFFFFFF, weight + 1))
        elif typ == 0x1:
            if flags & 0x8:  # PADDED
                payload = payload[1 : len(payload) - payload[0]]
            if flags & 0x20:  # PRIORITY fields in the HEADERS frame are not counted
                payload = payload[5:]
            block = payload
        elif typ == 0x9:
            block += payload
    pho = ",".join(name[1] for name in pseudo_order(block))
    return "|".join([";".join(settings), str(window), ",".join(priorities) or "0", pho])


def main():
    out = {}
    for path in sorted(HERE.glob("*.hello.hex")):
        name = path.name.removesuffix(".hello.hex")
        ch = client_hello(read_hex(path))
        out[name] = {"ja4": ja4(ch), "ja3_hash": ja3_hash(ch)}
        h2 = HERE / (name + ".h2.hex")
        if h2.exists():
            out[name]["h2"] = akamai(read_hex(h2))
    if "--json" in sys.argv:
        print(json.dumps(out, indent=2))
        return
    for name, v in out.items():
        print(name, v["ja4"], v["ja3_hash"], v.get("h2", "-"), sep="\n  ")


if __name__ == "__main__":
    main()

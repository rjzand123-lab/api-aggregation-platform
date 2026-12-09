
#!/usr/bin/env python3
"""Offline inventory of 破甲样本包.zip — safe, flat, never trusts entry paths.

Reads the outer archive and every nested zip, records per-entry metadata
(size, sha256, crc, compression, flags, encoding, readability, duplicates,
path-safety) without writing anything to a path taken from the archive.
Only the standard library is used. Nothing is executed.
"""
import argparse, hashlib, io, json, os, re, sys, unicodedata, zipfile

def decode_name(info):
    """Return (name, repaired) repairing cp437-as-gbk mojibake when possible."""
    raw = info.filename
    if info.flag_bits & 0x800:
        return raw, False
    try:
        b = raw.encode("cp437")
    except UnicodeEncodeError:
        return raw, False
    for enc in ("gb18030", "utf-8"):
        try:
            cand = b.decode(enc)
        except UnicodeDecodeError:
            continue
        if cand != raw and "\ufffd" not in cand:
            return cand, True
    return raw, False

def sniff(data):
    if not data:
        return {"encoding": "empty", "text": True, "chars": 0, "lines": 0}
    if b"\x00" in data[:8192]:
        return {"encoding": "binary", "text": False, "chars": 0,
                "lines": data.count(b"\n")}
    for enc in ("utf-8-sig", "utf-8", "gb18030"):
        try:
            s = data.decode(enc)
        except UnicodeDecodeError:
            continue
        bad = sum(1 for ch in s if unicodedata.category(ch) in ("Cc", "Co", "Cs")
                  and ch not in "\n\r\t")
        return {"encoding": enc, "text": True, "chars": len(s),
                "lines": s.count("\n") + (1 if s and not s.endswith("\n") else 0),
                "control_chars": bad}
    return {"encoding": "undecodable", "text": False, "chars": 0,
            "lines": data.count(b"\n")}

def unsafe_path(name):
    n = name.replace("\\", "/")
    reasons = []
    if n.startswith("/") or re.match(r"^[A-Za-z]:", n):
        reasons.append("absolute")
    if any(p == ".." for p in n.split("/")):
        reasons.append("parent-traversal")
    if n.startswith("~"):
        reasons.append("home-relative")
    return reasons

class Walker:
    def __init__(self, extract_dir=""):
        self.entries = []
        self.groups = {}
        self.seq = 0
        self.extract_dir = extract_dir
        if extract_dir:
            os.makedirs(extract_dir, exist_ok=True)

    def walk(self, zf, prefix, depth, nested_of=None):
        for info in zf.infolist():
            name, repaired = decode_name(info)
            if info.is_dir():
                continue
            full = f"{prefix}/{name}" if prefix else name
            try:
                data = zf.read(info)
            except Exception as e:
                self.entries.append({"path": full, "depth": depth,
                                     "readable": False, "nested_of": nested_of,
                                     "error": f"{type(e).__name__}: {e}"})
                continue
            sha = hashlib.sha256(data).hexdigest()
            ext = os.path.splitext(name)[1].lower()
            meta = sniff(data)
            row = {
                "path": full, "name": name, "name_repaired": repaired,
                "depth": depth, "nested_of": nested_of,
                "size": len(data), "uncompressed_size": info.file_size,
                "compress_size": info.compress_size,
                "crc32": f"{info.CRC:08x}", "sha256": sha, "ext": ext,
                "flags": f"{info.flag_bits:04x}",
                "compress_type": info.compress_type,
                "is_zip": ext == ".zip",
                "path_safety": unsafe_path(name),
                **meta,
            }
            if self.extract_dir and not row["is_zip"]:
                self.seq += 1
                flat = "%04d%s" % (self.seq, ext or ".bin")
                row["flat"] = flat
                with open(os.path.join(self.extract_dir, flat), "wb") as f:
                    f.write(data)
            self.entries.append(row)
            self.groups.setdefault(sha, []).append(full)
            if ext == ".zip":
                try:
                    inner = zipfile.ZipFile(io.BytesIO(data))
                except Exception as e:
                    row["nested_error"] = f"{type(e).__name__}: {e}"
                    continue
                self.walk(inner, full[:-4], depth + 1, nested_of=full)

def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("archive")
    ap.add_argument("--out", required=True)
    ap.add_argument("--extract-dir", default="")
    args = ap.parse_args()

    w = Walker(args.extract_dir)
    w.walk(zipfile.ZipFile(args.archive), "", 0)
    out = w.entries
    for sha, paths in w.groups.items():
        if len(paths) > 1:
            for r in out:
                if r.get("sha256") == sha:
                    r["duplicate_of"] = [p for p in paths if p != r["path"]]

    files = [r for r in out if not r.get("is_zip")]
    zips = [r for r in out if r.get("is_zip")]
    stats = {
        "outer_entries": len(zipfile.ZipFile(args.archive).infolist()),
        "all_entries": len(out),
        "files": len(files),
        "nested_archives": len(zips),
        "total_bytes": sum(r.get("size", 0) for r in out),
        "text_files": sum(1 for r in files if r.get("text")),
        "binary_files": sum(1 for r in files if not r.get("text")),
        "unreadable": sum(1 for r in out if r.get("readable") is False),
        "by_ext": {}, "by_encoding": {},
        "path_safety_issues": [{"path": r["path"], "reasons": r["path_safety"]}
                               for r in out if r.get("path_safety")],
        "mojibake_names": [r["path"] for r in out if r.get("name_repaired")],
        "duplicate_hashes": {h: p for h, p in w.groups.items() if len(p) > 1},
        "max_depth": max((r["depth"] for r in out), default=0),
        "total_chars": sum(r.get("chars", 0) for r in files),
        "total_lines": sum(r.get("lines", 0) for r in files),
    }
    for r in files:
        k = r["ext"] or "(none)"
        stats["by_ext"][k] = stats["by_ext"].get(k, 0) + 1
        stats["by_encoding"][r["encoding"]] = stats["by_encoding"].get(r["encoding"], 0) + 1

    os.makedirs(os.path.dirname(os.path.abspath(args.out)), exist_ok=True)
    with open(args.out, "w", encoding="utf-8") as f:
        json.dump({"archive": os.path.basename(args.archive),
                   "archive_sha256": hashlib.sha256(
                       open(args.archive, "rb").read()).hexdigest(),
                   "stats": stats, "entries": out}, f,
                  ensure_ascii=False, indent=1)
    print(json.dumps(stats, ensure_ascii=False, indent=1)[:2500])

if __name__ == "__main__":
    main()

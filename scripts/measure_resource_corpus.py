#!/usr/bin/env python3
"""Read-only measurement of artifact and workload files for Neuron V1 budget design.

The tool never extracts archives or follows filesystem symlinks. It reports
logical regular-file payload bytes, not allocated disk blocks or process
memory. It intentionally selects no runtime limits.
"""

from __future__ import annotations

import argparse
import json
import math
import os
import stat
import sys
import tarfile
import zipfile
from pathlib import Path, PurePosixPath
from typing import Any, Iterable

CHUNK_SIZE = 1024 * 1024
ARCHIVE_SUFFIXES = (".tar.gz", ".tgz", ".tar", ".tar.bz2", ".tar.xz", ".zip")
METRICS = (
    "source_bytes",
    "archive_bytes",
    "compressed_entry_bytes",
    "expanded_file_bytes",
    "entry_count",
    "regular_file_count",
    "directory_entry_count",
    "symlink_entry_count",
    "hardlink_entry_count",
    "special_entry_count",
    "max_file_bytes",
    "max_path_bytes",
    "max_path_depth",
    "absolute_path_entry_count",
    "traversal_path_entry_count",
    "payload_expansion_ratio",
)


class MeasurementError(Exception):
    """The input could not be measured safely or completely."""


def parse_input(spec: str) -> tuple[str, str, Path]:
    """Parse GROUP:LABEL=PATH while allowing '=' within PATH."""
    if "=" not in spec:
        raise argparse.ArgumentTypeError("input must be GROUP:LABEL=PATH")
    identity, raw_path = spec.split("=", 1)
    if ":" not in identity:
        raise argparse.ArgumentTypeError("input must include GROUP:LABEL")
    group, label = identity.split(":", 1)
    if not group.strip() or not label.strip() or not raw_path.strip():
        raise argparse.ArgumentTypeError("group, label, and path must be non-empty")
    return group.strip(), label.strip(), Path(raw_path).expanduser()


def _path_shape(name: str) -> tuple[int, int, int]:
    """Return (encoded bytes, depth, traversal components) for a POSIX archive path."""
    encoded = len(name.encode("utf-8", errors="surrogatepass"))
    parts = PurePosixPath(name).parts
    depth = len([part for part in parts if part not in ("", "/", ".")])
    traversal = sum(1 for part in parts if part == "..")
    return encoded, depth, traversal


def _check_limits(
    entry_count: int,
    expanded_bytes: int,
    max_entries: int | None,
    max_expanded_bytes: int | None,
    label: str,
) -> None:
    if max_entries is not None and entry_count > max_entries:
        raise MeasurementError(
            f"{label}: entry count exceeded audit cutoff ({entry_count} > {max_entries})"
        )
    if max_expanded_bytes is not None and expanded_bytes > max_expanded_bytes:
        raise MeasurementError(
            f"{label}: expanded bytes exceeded audit cutoff "
            f"({expanded_bytes} > {max_expanded_bytes})"
        )


def _empty_sample(group: str, label: str, path: Path, kind: str) -> dict[str, Any]:
    return {
        "group": group,
        "label": label,
        "source_name": path.name,
        "kind": kind,
        "source_bytes": 0,
        "archive_bytes": None,
        "compressed_entry_bytes": None,
        "expanded_file_bytes": 0,
        "entry_count": 0,
        "regular_file_count": 0,
        "directory_entry_count": 0,
        "symlink_entry_count": 0,
        "hardlink_entry_count": 0,
        "special_entry_count": 0,
        "max_file_bytes": 0,
        "max_path_bytes": 0,
        "max_path_depth": 0,
        "absolute_path_entry_count": 0,
        "traversal_path_entry_count": 0,
        "payload_expansion_ratio": None,
    }


def _record_path(sample: dict[str, Any], name: str) -> None:
    path_bytes, depth, traversal = _path_shape(name)
    sample["max_path_bytes"] = max(sample["max_path_bytes"], path_bytes)
    sample["max_path_depth"] = max(sample["max_path_depth"], depth)
    if PurePosixPath(name).is_absolute():
        sample["absolute_path_entry_count"] += 1
    if traversal:
        sample["traversal_path_entry_count"] += 1


def _measure_directory(
    group: str,
    label: str,
    path: Path,
    max_entries: int | None,
    max_expanded_bytes: int | None,
) -> dict[str, Any]:
    sample = _empty_sample(group, label, path, "directory")
    stack: list[tuple[Path, PurePosixPath]] = [(path, PurePosixPath())]

    while stack:
        current, relative_dir = stack.pop()
        try:
            with os.scandir(current) as iterator:
                entries = sorted(iterator, key=lambda entry: entry.name, reverse=True)
        except OSError as exc:
            raise MeasurementError(f"{label}: cannot enumerate {current}: {exc}") from exc

        for entry in entries:
            relative = relative_dir / entry.name
            name = relative.as_posix()
            try:
                info = entry.stat(follow_symlinks=False)
            except OSError as exc:
                raise MeasurementError(f"{label}: cannot stat {name}: {exc}") from exc

            sample["entry_count"] += 1
            _record_path(sample, name)

            if stat.S_ISLNK(info.st_mode):
                sample["symlink_entry_count"] += 1
            elif stat.S_ISDIR(info.st_mode):
                sample["directory_entry_count"] += 1
                stack.append((Path(entry.path), relative))
            elif stat.S_ISREG(info.st_mode):
                size = info.st_size
                if size < 0:
                    raise MeasurementError(f"{label}: negative file size for {name}")
                sample["regular_file_count"] += 1
                sample["expanded_file_bytes"] += size
                sample["max_file_bytes"] = max(sample["max_file_bytes"], size)
                sample["source_bytes"] += size
            else:
                sample["special_entry_count"] += 1

            _check_limits(
                sample["entry_count"],
                sample["expanded_file_bytes"],
                max_entries,
                max_expanded_bytes,
                label,
            )

    return sample


def _measure_tar(
    group: str,
    label: str,
    path: Path,
    archive_bytes: int,
    max_entries: int | None,
    max_expanded_bytes: int | None,
) -> dict[str, Any]:
    sample = _empty_sample(group, label, path, "tar")
    sample["source_bytes"] = archive_bytes
    sample["archive_bytes"] = archive_bytes

    try:
        with tarfile.open(path, mode="r|*") as archive:
            for member in archive:
                name = member.name
                sample["entry_count"] += 1
                _record_path(sample, name)
                _check_limits(
                    sample["entry_count"],
                    sample["expanded_file_bytes"],
                    max_entries,
                    max_expanded_bytes,
                    label,
                )

                if member.isdir():
                    sample["directory_entry_count"] += 1
                elif member.issym():
                    sample["symlink_entry_count"] += 1
                elif member.islnk():
                    sample["hardlink_entry_count"] += 1
                elif member.isreg():
                    if member.size < 0:
                        raise MeasurementError(f"{label}: negative size for archive entry {name!r}")
                    stream = archive.extractfile(member)
                    actual_size = 0
                    if stream is not None:
                        with stream:
                            while True:
                                read_size = CHUNK_SIZE
                                if max_expanded_bytes is not None:
                                    remaining = max_expanded_bytes - sample["expanded_file_bytes"]
                                    read_size = max(1, min(CHUNK_SIZE, remaining + 1))
                                chunk = stream.read(read_size)
                                if not chunk:
                                    break
                                actual_size += len(chunk)
                                sample["expanded_file_bytes"] += len(chunk)
                                _check_limits(
                                    sample["entry_count"],
                                    sample["expanded_file_bytes"],
                                    max_entries,
                                    max_expanded_bytes,
                                    label,
                                )
                    if actual_size != member.size:
                        raise MeasurementError(
                            f"{label}: archive entry {name!r} yielded {actual_size} bytes, "
                            f"header declared {member.size}"
                        )
                    sample["regular_file_count"] += 1
                    sample["max_file_bytes"] = max(sample["max_file_bytes"], actual_size)
                else:
                    sample["special_entry_count"] += 1

                _check_limits(
                    sample["entry_count"],
                    sample["expanded_file_bytes"],
                    max_entries,
                    max_expanded_bytes,
                    label,
                )
    except MeasurementError:
        raise
    except (OSError, EOFError, tarfile.TarError) as exc:
        raise MeasurementError(f"{label}: cannot read archive {path.name}: {exc}") from exc

    if archive_bytes:
        sample["payload_expansion_ratio"] = (
            sample["expanded_file_bytes"] / archive_bytes
        )
    return sample


def _measure_zip(
    group: str,
    label: str,
    path: Path,
    archive_bytes: int,
    max_entries: int | None,
    max_expanded_bytes: int | None,
) -> dict[str, Any]:
    """Measure a ZIP package by streaming regular member contents.

    zipfile reads the ZIP central directory into memory. This is appropriate
    for measuring trusted CI/release candidates, not for validating hostile ZIPs.
    """
    sample = _empty_sample(group, label, path, "zip")
    sample["source_bytes"] = archive_bytes
    sample["archive_bytes"] = archive_bytes
    sample["compressed_entry_bytes"] = 0

    try:
        with zipfile.ZipFile(path, mode="r") as archive:
            for member in archive.infolist():
                name = member.filename
                sample["entry_count"] += 1
                _record_path(sample, name)
                _check_limits(
                    sample["entry_count"],
                    sample["expanded_file_bytes"],
                    max_entries,
                    max_expanded_bytes,
                    label,
                )

                mode = (member.external_attr >> 16) & 0xFFFF
                file_type = stat.S_IFMT(mode)
                if member.is_dir():
                    sample["directory_entry_count"] += 1
                elif file_type == stat.S_IFLNK:
                    sample["symlink_entry_count"] += 1
                elif file_type in (0, stat.S_IFREG):
                    actual_size = 0
                    with archive.open(member, mode="r") as stream:
                        while True:
                            read_size = CHUNK_SIZE
                            if max_expanded_bytes is not None:
                                remaining = max_expanded_bytes - sample["expanded_file_bytes"]
                                read_size = max(1, min(CHUNK_SIZE, remaining + 1))
                            chunk = stream.read(read_size)
                            if not chunk:
                                break
                            actual_size += len(chunk)
                            sample["expanded_file_bytes"] += len(chunk)
                            _check_limits(
                                sample["entry_count"],
                                sample["expanded_file_bytes"],
                                max_entries,
                                max_expanded_bytes,
                                label,
                            )
                    if actual_size != member.file_size:
                        raise MeasurementError(
                            f"{label}: ZIP entry {name!r} yielded {actual_size} bytes, "
                            f"directory declared {member.file_size}"
                        )
                    sample["regular_file_count"] += 1
                    sample["compressed_entry_bytes"] += member.compress_size
                    sample["max_file_bytes"] = max(sample["max_file_bytes"], actual_size)
                else:
                    sample["special_entry_count"] += 1
    except MeasurementError:
        raise
    except (OSError, EOFError, RuntimeError, NotImplementedError, zipfile.BadZipFile) as exc:
        raise MeasurementError(f"{label}: cannot read ZIP archive {path.name}: {exc}") from exc

    if archive_bytes:
        sample["payload_expansion_ratio"] = (
            sample["expanded_file_bytes"] / archive_bytes
        )
    return sample


def measure_input(
    group: str,
    label: str,
    path: Path,
    max_entries: int | None = None,
    max_expanded_bytes: int | None = None,
) -> dict[str, Any]:
    """Measure a regular file, tar/ZIP archive, or directory without extraction."""
    try:
        info = os.lstat(path)
    except OSError as exc:
        raise MeasurementError(f"{label}: cannot inspect {path}: {exc}") from exc

    if stat.S_ISLNK(info.st_mode):
        raise MeasurementError(f"{label}: input root is a symbolic link")
    if stat.S_ISDIR(info.st_mode):
        return _measure_directory(group, label, path, max_entries, max_expanded_bytes)
    if not stat.S_ISREG(info.st_mode):
        raise MeasurementError(f"{label}: input is not a regular file or directory")

    lowered = path.name.lower()
    if lowered.endswith(".zip"):
        return _measure_zip(
            group, label, path, info.st_size, max_entries, max_expanded_bytes
        )
    if lowered.endswith(ARCHIVE_SUFFIXES[:-1]):
        return _measure_tar(
            group, label, path, info.st_size, max_entries, max_expanded_bytes
        )

    sample = _empty_sample(group, label, path, "file")
    size = info.st_size
    if size < 0:
        raise MeasurementError(f"{label}: negative file size")
    sample.update(
        {
            "source_bytes": size,
            "expanded_file_bytes": size,
            "entry_count": 1,
            "regular_file_count": 1,
            "max_file_bytes": size,
        }
    )
    _record_path(sample, path.name)
    _check_limits(1, size, max_entries, max_expanded_bytes, label)
    return sample


def _percentile(values: list[int | float], probability: float) -> int | float:
    """Nearest-rank percentile: sorted[ceil(p*n)-1]."""
    ordered = sorted(values)
    rank = max(1, math.ceil(probability * len(ordered)))
    return ordered[rank - 1]


def summarize(samples: list[dict[str, Any]]) -> dict[str, Any]:
    """Summarize numeric measurements by group and across the supplied corpus."""
    def summarize_group(group_samples: list[dict[str, Any]]) -> dict[str, Any]:
        metrics: dict[str, Any] = {}
        for metric in METRICS:
            values = [
                sample[metric]
                for sample in group_samples
                if sample.get(metric) is not None
            ]
            if not values:
                continue
            metrics[metric] = {
                "count": len(values),
                "p50": _percentile(values, 0.50),
                "p95": _percentile(values, 0.95),
                "p99": _percentile(values, 0.99),
                "max": max(values),
            }
        return {"sample_count": len(group_samples), "metrics": metrics}

    groups: dict[str, list[dict[str, Any]]] = {}
    for sample in samples:
        groups.setdefault(sample["group"], []).append(sample)

    return {
        "overall": summarize_group(samples),
        "groups": {
            group: summarize_group(sorted(group_samples, key=lambda item: item["label"]))
            for group, group_samples in sorted(groups.items())
        },
    }


def build_report(samples: list[dict[str, Any]]) -> dict[str, Any]:
    return {
        "schema_version": 1,
        "percentile_method": "nearest-rank",
        "measurement_semantics": {
            "tar_expanded_file_bytes": (
                "Actual bytes read from regular file entries; excludes tar headers, "
                "padding, links, and directory records."
            ),
            "zip_expanded_file_bytes": (
                "Actual bytes read from regular ZIP file entries; excludes directory "
                "records, links, and special entries."
            ),
            "compressed_entry_bytes": (
                "Sum of compressed sizes reported for regular ZIP members; unavailable for tar inputs."
            ),
            "directory_bytes": (
                "Sum of logical sizes for regular files; symlinks are counted but never followed."
            ),
            "file_bytes": "The regular file's logical size.",
            "source_bytes": (
                 "Compressed archive size for tar and ZIP inputs; otherwise regular-file bytes "
                "for a directory or the file size for a single-file input."
            ),
            "payload_expansion_ratio": (
                "Regular-file payload bytes divided by compressed tar/ZIP archive bytes; "
                "reported only for archive inputs."
            ),
        },
        "samples": sorted(samples, key=lambda item: (item["group"], item["label"])),
        **summarize(samples),
        "limitations": [
            "This is a read-only measurement tool; it never extracts an archive.",
            "Symlink entries are counted but not traversed or dereferenced.",
            "Logical file sizes do not measure allocated disk blocks or staging overhead.",
            "It does not measure CPU time, peak memory, protocol payloads, WASI growth/cache, or concurrency.",
            "Measurements describe only the inputs supplied by the operator; they are not a release-corpus claim.",
            "ZIP measurement reads the central directory into memory; use it for trusted build candidates, not hostile-input validation.",
            "The tool selects no runtime defaults or safety ceilings.",
        ],
    }


def parse_args(argv: Iterable[str] | None = None) -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        description=(
            "Measure a supplied Neuron artifact/workload corpus without extracting "
            "archives or selecting runtime limits."
        )
    )
    parser.add_argument(
        "--input",
        action="append",
        required=True,
        type=parse_input,
        metavar="GROUP:LABEL=PATH",
        help="Add one sample; repeat to build release/workload/platform groups.",
    )
    parser.add_argument(
        "--max-entries",
        type=int,
        default=None,
        help="Optional audit cutoff; this is not a proposed Neuron runtime limit.",
    )
    parser.add_argument(
        "--max-expanded-bytes",
        type=int,
        default=None,
        help="Optional audit cutoff for regular-file payload bytes.",
    )
    parser.add_argument(
        "--output",
        type=Path,
        default=None,
        help="Write JSON to this file instead of stdout.",
    )
    args = parser.parse_args(argv)
    for name in ("max_entries", "max_expanded_bytes"):
        value = getattr(args, name)
        if value is not None and value < 0:
            parser.error(f"--{name.replace('_', '-')} must be non-negative")

    identities = [(group, label) for group, label, _ in args.input]
    if len(identities) != len(set(identities)):
        parser.error("group/label pairs must be unique")
    return args


def main(argv: Iterable[str] | None = None) -> int:
    args = parse_args(argv)
    try:
        samples = [
            measure_input(
                group,
                label,
                path,
                max_entries=args.max_entries,
                max_expanded_bytes=args.max_expanded_bytes,
            )
            for group, label, path in args.input
        ]
        output = json.dumps(build_report(samples), indent=2, sort_keys=True) + "\n"
        if args.output is None:
            sys.stdout.write(output)
        else:
            args.output.write_text(output, encoding="utf-8")
    except (MeasurementError, OSError, ValueError) as exc:
        print(f"resource-corpus measurement failed: {exc}", file=sys.stderr)
        return 2
    return 0


if __name__ == "__main__":
    raise SystemExit(main())

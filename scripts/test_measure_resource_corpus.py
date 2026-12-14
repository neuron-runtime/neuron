from __future__ import annotations

import contextlib
import io
import os
import stat
import sys
import tarfile
import zipfile
import tempfile
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))

from measure_resource_corpus import (  # noqa: E402
    MeasurementError,
    _percentile,
    build_report,
    main,
    measure_input,
    parse_input,
    summarize,
)


class ResourceCorpusMeasurementTests(unittest.TestCase):
    def setUp(self) -> None:
        self.temp_dir = tempfile.TemporaryDirectory()
        self.root = Path(self.temp_dir.name)

    def tearDown(self) -> None:
        self.temp_dir.cleanup()

    def make_archive(self, name: str = "runtime.tar.gz") -> Path:
        archive_path = self.root / name
        with tarfile.open(archive_path, "w:gz") as archive:
            binary = b"runtime-payload"
            info = tarfile.TarInfo("bin/runtime")
            info.size = len(binary)
            info.mode = 0o755
            import io as io_module

            archive.addfile(info, io_module.BytesIO(binary))

            directory = tarfile.TarInfo("config")
            directory.type = tarfile.DIRTYPE
            archive.addfile(directory)

            nested = b"configuration"
            config = tarfile.TarInfo("config/runtime.json")
            config.size = len(nested)
            archive.addfile(config, io_module.BytesIO(nested))

            symbolic = tarfile.TarInfo("linked-runtime")
            symbolic.type = tarfile.SYMTYPE
            symbolic.linkname = "bin/runtime"
            archive.addfile(symbolic)

            hardlink = tarfile.TarInfo("hardlinked-runtime")
            hardlink.type = tarfile.LNKTYPE
            hardlink.linkname = "bin/runtime"
            archive.addfile(hardlink)

            fifo = tarfile.TarInfo("runtime-pipe")
            fifo.type = tarfile.FIFOTYPE
            archive.addfile(fifo)

            traversal = b"not-extracted"
            escape = tarfile.TarInfo("../outside.txt")
            escape.size = len(traversal)
            archive.addfile(escape, io_module.BytesIO(traversal))
        return archive_path

    def test_tar_measurement_counts_payload_and_entry_types_without_extracting(self) -> None:
        archive = self.make_archive()
        outside = self.root / "outside.txt"

        sample = measure_input("release", "linux-amd64", archive)

        self.assertEqual(sample["kind"], "tar")
        self.assertEqual(sample["archive_bytes"], archive.stat().st_size)
        self.assertEqual(sample["source_bytes"], archive.stat().st_size)
        self.assertEqual(sample["expanded_file_bytes"], len(b"runtime-payload") + len(b"configuration") + len(b"not-extracted"))
        self.assertEqual(sample["regular_file_count"], 3)
        self.assertEqual(sample["directory_entry_count"], 1)
        self.assertEqual(sample["symlink_entry_count"], 1)
        self.assertEqual(sample["hardlink_entry_count"], 1)
        self.assertEqual(sample["special_entry_count"], 1)
        self.assertEqual(sample["entry_count"], 7)
        self.assertEqual(sample["max_file_bytes"], len(b"runtime-payload"))
        self.assertEqual(sample["max_path_depth"], 2)
        self.assertEqual(sample["traversal_path_entry_count"], 1)
        self.assertAlmostEqual(
            sample["payload_expansion_ratio"],
            sample["expanded_file_bytes"] / sample["archive_bytes"],
        )
        self.assertFalse(outside.exists(), "measurement must never extract archive entries")

    def test_zip_measurement_counts_windows_package_contents(self) -> None:
        zip_path = self.root / "neuron-windows.zip"
        with zipfile.ZipFile(zip_path, "w", compression=zipfile.ZIP_DEFLATED) as archive:
            cli = zipfile.ZipInfo("neuron/neuron.exe")
            cli.external_attr = (stat.S_IFREG | 0o755) << 16
            archive.writestr(cli, b"cli-binary")

            nore = zipfile.ZipInfo("neuron/nore.exe")
            nore.external_attr = (stat.S_IFREG | 0o755) << 16
            archive.writestr(nore, b"nore-binary")

            directory = zipfile.ZipInfo("neuron/share/")
            directory.external_attr = (stat.S_IFDIR | 0o755) << 16
            archive.writestr(directory, b"")

            symbolic = zipfile.ZipInfo("neuron/runtime-link")
            symbolic.create_system = 3
            symbolic.external_attr = (stat.S_IFLNK | 0o777) << 16
            archive.writestr(symbolic, "neuron.exe")

            fifo = zipfile.ZipInfo("neuron/pipe")
            fifo.create_system = 3
            fifo.external_attr = (stat.S_IFIFO | 0o644) << 16
            archive.writestr(fifo, b"")

            traversal = zipfile.ZipInfo("../escape")
            traversal.external_attr = (stat.S_IFREG | 0o644) << 16
            archive.writestr(traversal, b"path-escape")

        sample = measure_input("release", "windows-amd64", zip_path)

        self.assertEqual(sample["kind"], "zip")
        self.assertEqual(sample["archive_bytes"], zip_path.stat().st_size)
        self.assertEqual(sample["entry_count"], 6)
        self.assertEqual(sample["regular_file_count"], 3)
        self.assertEqual(sample["directory_entry_count"], 1)
        self.assertEqual(sample["symlink_entry_count"], 1)
        self.assertEqual(sample["special_entry_count"], 1)
        self.assertEqual(
            sample["expanded_file_bytes"],
            len(b"cli-binary") + len(b"nore-binary") + len(b"path-escape"),
        )
        self.assertGreater(sample["compressed_entry_bytes"], 0)
        self.assertEqual(sample["traversal_path_entry_count"], 1)

    def test_directory_measurement_never_follows_symlinks(self) -> None:
        directory = self.root / "package"
        (directory / "nested").mkdir(parents=True)
        (directory / "nested" / "runtime.bin").write_bytes(b"runtime")
        external = self.root / "external"
        external.mkdir()
        (external / "secret.bin").write_bytes(b"must-not-be-counted")
        link = directory / "linked-directory"
        try:
            link.symlink_to(external, target_is_directory=True)
        except (OSError, NotImplementedError) as exc:
            self.skipTest(f"symlink creation is unavailable: {exc}")

        sample = measure_input("release", "local-tree", directory)

        self.assertEqual(sample["kind"], "directory")
        self.assertEqual(sample["entry_count"], 3)
        self.assertEqual(sample["regular_file_count"], 1)
        self.assertEqual(sample["symlink_entry_count"], 1)
        self.assertEqual(sample["expanded_file_bytes"], len(b"runtime"))
        self.assertEqual(sample["source_bytes"], len(b"runtime"))
        self.assertIsNone(sample["archive_bytes"])
        self.assertIsNone(sample["payload_expansion_ratio"])

    def test_root_symlink_is_rejected(self) -> None:
        target = self.root / "target"
        target.mkdir()
        link = self.root / "root-link"
        try:
            link.symlink_to(target, target_is_directory=True)
        except (OSError, NotImplementedError) as exc:
            self.skipTest(f"symlink creation is unavailable: {exc}")

        with self.assertRaisesRegex(MeasurementError, "root is a symbolic link"):
            measure_input("release", "linked-root", link)

    def test_single_file_measurement(self) -> None:
        path = self.root / "assembly-request.json"
        path.write_bytes(b'{"capability":"example"}')

        sample = measure_input("workload", "assembly-request", path)

        self.assertEqual(sample["kind"], "file")
        self.assertEqual(sample["source_bytes"], path.stat().st_size)
        self.assertEqual(sample["expanded_file_bytes"], path.stat().st_size)
        self.assertEqual(sample["entry_count"], 1)
        self.assertEqual(sample["regular_file_count"], 1)
        self.assertIsNone(sample["archive_bytes"])

    def test_audit_cutoffs_are_opt_in_and_enforced(self) -> None:
        archive = self.make_archive()
        with self.assertRaisesRegex(MeasurementError, "entry count exceeded"):
            measure_input("release", "limited-entries", archive, max_entries=2)

        with self.assertRaisesRegex(MeasurementError, "expanded bytes exceeded"):
            measure_input(
                "release",
                "limited-bytes",
                archive,
                max_expanded_bytes=4,
            )

    def test_percentiles_use_nearest_rank(self) -> None:
        values = [4, 1, 3, 2]
        self.assertEqual(_percentile(values, 0.50), 2)
        self.assertEqual(_percentile(values, 0.95), 4)
        self.assertEqual(_percentile(values, 0.99), 4)

    def test_report_summarizes_by_group_and_overall(self) -> None:
        first = {"group": "release", "label": "linux", "source_bytes": 10}
        second = {"group": "release", "label": "windows", "source_bytes": 20}
        third = {"group": "workload", "label": "request", "source_bytes": 5}

        result = summarize([first, second, third])
        self.assertEqual(result["overall"]["sample_count"], 3)
        self.assertEqual(result["overall"]["metrics"]["source_bytes"]["p50"], 10)
        self.assertEqual(result["groups"]["release"]["sample_count"], 2)
        self.assertEqual(result["groups"]["release"]["metrics"]["source_bytes"]["max"], 20)
        self.assertEqual(build_report([first])["schema_version"], 1)

    def test_input_parser_allows_equals_in_path(self) -> None:
        group, label, path = parse_input("release:runtime=dist/runtime=linux.tar.gz")
        self.assertEqual(group, "release")
        self.assertEqual(label, "runtime")
        self.assertEqual(str(path), "dist/runtime=linux.tar.gz")

    def test_cli_writes_json_report(self) -> None:
        path = self.root / "request.json"
        path.write_text("{}", encoding="utf-8")
        output = self.root / "report.json"

        stdout = io.StringIO()
        with contextlib.redirect_stdout(stdout):
            result = main(
                [
                    "--input",
                    f"workload:request={path}",
                    "--output",
                    str(output),
                ]
            )

        self.assertEqual(result, 0)
        self.assertEqual(stdout.getvalue(), "")
        self.assertEqual(__import__("json").loads(output.read_text(encoding="utf-8"))["schema_version"], 1)

    def test_cli_rejects_duplicate_group_label_pairs(self) -> None:
        path = self.root / "one.json"
        path.write_text("{}", encoding="utf-8")
        with self.assertRaises(SystemExit):
            with contextlib.redirect_stderr(io.StringIO()):
                main(
                    [
                        "--input",
                        f"workload:same={path}",
                        "--input",
                        f"workload:same={path}",
                    ]
                )


if __name__ == "__main__":
    unittest.main()

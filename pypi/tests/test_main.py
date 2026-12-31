import contextlib
import os
import stat
import sys
from unittest import mock
import pytest
from toolbox_server import main


def _temporary_as_file(path, *, create=True, mode=None):
    state = {"cleaned_up": False}

    @contextlib.contextmanager
    def _fake_as_file(_resource):
        if create:
            path.write_bytes(b"#!/bin/sh\nexit 0\n")
            if mode is not None and os.name != "nt":
                os.chmod(path, mode)
        try:
            yield path
        finally:
            if create:
                path.unlink(missing_ok=True)
            state["cleaned_up"] = True

    return _fake_as_file, state


def test_get_binary_path_returns_existing_file():
    with main.get_binary_path() as path:
        assert os.path.exists(path)
        assert os.path.isfile(path)


def test_get_binary_path_returns_executable_file():
    # Catches a missing `chmod +x` in the wheel-build pipeline — the file
    # would still exist but `subprocess.run` would fail with permission denied.
    with main.get_binary_path() as path:
        assert os.access(path, os.X_OK), f"{path} is not executable"


def test_run_help(monkeypatch):
    # Mock sys.argv to run with --help
    monkeypatch.setattr(sys, "argv", ["toolbox-server", "--help"])

    # We expect sys.exit(0)
    with pytest.raises(SystemExit) as excinfo:
        main.run()
    assert excinfo.value.code == 0


def test_run_error_handling(monkeypatch):
    # Mock get_binary_path to raise FileNotFoundError
    with mock.patch("toolbox_server.main.get_binary_path", side_effect=FileNotFoundError("Mocked binary not found")):
        with pytest.raises(SystemExit) as excinfo:
            main.run()
        assert excinfo.value.code == 1


def test_run_keeps_as_file_resource_alive_during_execution(monkeypatch, tmp_path):
    extracted = tmp_path / "toolbox"
    fake_as_file, state = _temporary_as_file(extracted, mode=0o600)
    observed = {}

    def fake_run(cmd):
        path = cmd[0]
        observed["exists"] = os.path.exists(path)
        observed["executable"] = os.access(path, os.X_OK)
        if os.name != "nt":
            observed["mode"] = stat.S_IMODE(os.stat(path).st_mode)
        observed["cleaned_up_during_run"] = state["cleaned_up"]
        return mock.Mock(returncode=0)

    monkeypatch.setattr(sys, "argv", ["toolbox-server", "--version"])
    with mock.patch("toolbox_server.main.resources.as_file", side_effect=fake_as_file):
        with mock.patch("toolbox_server.main.subprocess.run", side_effect=fake_run):
            with pytest.raises(SystemExit) as excinfo:
                main.run()

    assert excinfo.value.code == 0
    assert observed["exists"] is True
    assert observed["executable"] is True
    assert observed["cleaned_up_during_run"] is False
    if os.name != "nt":
        assert observed["mode"] == 0o700
    assert state["cleaned_up"] is True
    assert not extracted.exists()


def test_run_cleans_up_as_file_resource_on_interrupt(monkeypatch, tmp_path):
    extracted = tmp_path / "toolbox"
    fake_as_file, state = _temporary_as_file(extracted, mode=0o700)

    monkeypatch.setattr(sys, "argv", ["toolbox-server", "--version"])
    with mock.patch("toolbox_server.main.resources.as_file", side_effect=fake_as_file):
        with mock.patch("toolbox_server.main.subprocess.run", side_effect=KeyboardInterrupt):
            with pytest.raises(SystemExit) as excinfo:
                main.run()

    assert excinfo.value.code == 1
    assert state["cleaned_up"] is True
    assert not extracted.exists()


def test_get_binary_path_propagates_caller_error_and_cleans_up(tmp_path):
    extracted = tmp_path / "toolbox"
    fake_as_file, state = _temporary_as_file(extracted)

    with mock.patch("toolbox_server.main.resources.as_file", side_effect=fake_as_file):
        with pytest.raises(RuntimeError, match="boom"):
            with main.get_binary_path() as path:
                assert os.path.exists(path)
                raise RuntimeError("boom")

    assert state["cleaned_up"] is True
    assert not extracted.exists()


def test_get_binary_path_missing_file_cleans_up(tmp_path):
    missing = tmp_path / "missing-toolbox"
    fake_as_file, state = _temporary_as_file(missing, create=False)

    with mock.patch("toolbox_server.main.resources.as_file", side_effect=fake_as_file):
        with pytest.raises(FileNotFoundError):
            with main.get_binary_path():
                pass

    assert state["cleaned_up"] is True

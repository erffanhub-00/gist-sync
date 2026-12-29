"""Shared test helpers: Windows-robust temp cleanup.

On Windows, deleting a tree that contains git pack files or files a
just-finished subprocess touched can fail transiently with
PermissionError (WinError 32, file in use) or read-only files
(WinError 5). Cleanup retries briefly and clears read-only bits
instead of failing the test in teardown. This is test-only: product
code never deletes user folders this way.
"""

import os
import shutil
import stat
import time
from pathlib import Path


def _make_writable(func, path, _exc):
    try:
        os.chmod(path, stat.S_IWRITE | stat.S_IREAD)
    except OSError:
        pass
    try:
        func(path)
    except OSError:
        pass


def robust_rmtree(path):
    path = Path(path)
    for attempt in range(10):
        if not path.exists():
            return
        try:
            if hasattr(shutil, "onexc"):  # Python 3.12+
                shutil.rmtree(path, onexc=_make_writable)
            else:
                shutil.rmtree(path, onerror=_make_writable)
        except OSError:
            pass
        if not path.exists():
            return
        time.sleep(0.2 * (attempt + 1))
    # Last resort: leave the temp dir to the OS rather than erroring
    # the whole test run in teardown.
    shutil.rmtree(path, ignore_errors=True)


def cleanup_tmp(tmp):
    """addCleanup target for a tempfile.TemporaryDirectory."""
    robust_rmtree(tmp.name)
    # Prevent TemporaryDirectory.__del__ from retrying and warning.
    finalizer = getattr(tmp, "_finalizer", None)
    if finalizer is not None:
        finalizer.detach()


import contextlib
import tempfile


@contextlib.contextmanager
def temp_dir():
    """TemporaryDirectory with Windows-robust cleanup; yields str."""
    tmp = tempfile.TemporaryDirectory()
    try:
        yield tmp.name
    finally:
        cleanup_tmp(tmp)

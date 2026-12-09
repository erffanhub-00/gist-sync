"""Terminal output: colors only on a terminal, English only.

Persian does not render correctly in the terminal, so everything
the program prints is English. The menu and status lines use
colors when the output is a terminal; piped output stays plain.
"""

import re
import sys


def sanitize(text):
    """Strip control chars so remote names cannot inject terminal escapes."""
    return re.sub(r'[\x00-\x1f\x7f-\x9f]', '', str(text))


def paint(text, code, stream=None):
    """Color text with an ANSI code, only when the stream is a terminal."""
    if stream is None:
        stream = sys.stdout
    try:
        is_tty = stream.isatty()
    except Exception:
        is_tty = False
    if is_tty:
        return f"\033[{code}m{text}\033[0m"
    return text


def info(message):
    message = sanitize(message)
    print(f"[{paint('INFO', '36')}] {message}")


def ok(message):
    message = sanitize(message)
    print(f"[{paint('OK', '32')}] {message}")


def skip(message):
    message = sanitize(message)
    print(f"[{paint('SKIP', '33')}] {message}")


def fail(message):
    message = sanitize(message)
    print(f"[{paint('FAIL', '31')}] {message}")


def error(message):
    message = sanitize(message)
    print(f"[{paint('ERROR', '31', sys.stderr)}] {message}", file=sys.stderr)

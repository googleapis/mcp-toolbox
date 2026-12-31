import contextlib
import os
import platform
import stat
import subprocess
import sys
from importlib import resources
import toolbox_server


@contextlib.contextmanager
def get_binary_path():
    """Yields the path to the embedded Go binary while keeping its resource active."""
    system = platform.system()
    bin_name = "toolbox.exe" if system == "Windows" else "toolbox"

    with contextlib.ExitStack() as stack:
        try:
            binary_resource = resources.files(toolbox_server) / "bin" / bin_name
            executable_path = stack.enter_context(resources.as_file(binary_resource))
            if not executable_path.is_file():
                raise FileNotFoundError(f"Binary not found at {executable_path}")
        except Exception as e:
            raise FileNotFoundError(
                f"Could not locate binary {bin_name} for {system}: {e}"
            ) from e
        yield str(executable_path)


def run():
    """Executes the embedded Go binary."""
    if sys.version_info < (3, 9):
        print("Error: toolbox-server requires Python 3.9 or higher.", file=sys.stderr)
        sys.exit(1)

    try:
        with get_binary_path() as binary_path:
            try:
                if not os.access(binary_path, os.X_OK):
                    os.chmod(binary_path, stat.S_IMODE(os.stat(binary_path).st_mode) | stat.S_IXUSR)

                # Run the binary and pass through all command-line arguments.
                # We use subprocess.run since it is simpler and handles process wait automatically.
                result = subprocess.run([binary_path] + sys.argv[1:])
            except KeyboardInterrupt:
                print("Toolbox execution interrupted.", file=sys.stderr)
                sys.exit(1)
            except Exception as e:
                print(f"Error running toolbox binary: {e}", file=sys.stderr)
                sys.exit(1)
    except FileNotFoundError as e:
        print(f"Error: {e}", file=sys.stderr)
        sys.exit(1)

    sys.exit(result.returncode)


if __name__ == "__main__":
    run()

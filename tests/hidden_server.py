"""hidden_server.py - runs a Python server with what it prints in files.

Start-HiddenServer in hidden_server.ps1 starts a job's servers through this, in
a hidden window that shows nothing they print. Start-Process could send their
output to files itself, but then it hands a server the handles of the step
that started it, the step's output among them, and the runner ends a step's
processes once its shell has exited and its output is still open, so a server
a later step needs would be gone.

    python hidden_server.py <log> <seconds> -m <module> [arguments...]
    python hidden_server.py <log> <seconds> <script> [arguments...]

It writes <log>.out and <log>.err, a line at a time. A server stuck before it
listens prints nothing, so until it listens it also writes where Python is,
every <seconds>, to <log>.stack.
"""

import _thread
import runpy
import socketserver
import sys
import time

log, seconds, *command = sys.argv[1:]
sys.stdout = open(f"{log}.out", "w", buffering=1, encoding="utf-8")
sys.stderr = open(f"{log}.err", "w", buffering=1, encoding="utf-8")
stacks = open(f"{log}.stack", "w", encoding="utf-8")
server_thread = _thread.get_ident()
stacks_lock = _thread.allocate_lock()
is_listening = False


# faulthandler's watchdog read the server's frames without the GIL, and a read
# while an import changed them ended the server with 0xC0000005. This thread
# reads them under the GIL, as Python's own code does.
def write_stacks_until_listening() -> None:
    started = time.monotonic()
    while True:
        time.sleep(float(seconds))
        with stacks_lock:
            if is_listening:
                return
            frame = sys._current_frames().get(server_thread)
            lines = [f"After {time.monotonic() - started:.1f} s, most recent call first:\n"]
            while frame is not None:
                lines.append(f'  File "{frame.f_code.co_filename}", line {frame.f_lineno} in {frame.f_code.co_name}\n')
                frame = frame.f_back
            stacks.writelines(lines)
            stacks.flush()


# Each server the jobs start is a socketserver.TCPServer, which listens here.
listen = socketserver.TCPServer.server_activate


def listen_and_stop_stacks(server: socketserver.TCPServer) -> None:
    global is_listening
    listen(server)
    with stacks_lock:
        is_listening = True


socketserver.TCPServer.server_activate = listen_and_stop_stacks
_thread.start_new_thread(write_stacks_until_listening, ())
if command[0] == "-m":
    sys.argv = command[1:]
    runpy.run_module(command[1], run_name="__main__", alter_sys=True)
else:
    sys.argv = command
    runpy.run_path(command[0], run_name="__main__")

# Runs inside the sandbox. The first line of the input is the job; after it, the input and the original
# output carry the calls to the tools. What the script prints goes to the error output.
import atexit, json, linecache, os, queue, resource, sys, threading, traceback, types

answers = os.fdopen(os.dup(0), "r", encoding="utf-8")
calls = os.fdopen(os.dup(1), "w", encoding="utf-8")
os.dup2(os.open(os.devnull, os.O_RDONLY), 0)
os.dup2(2, 1)
sys.stdout.reconfigure(line_buffering=True)

job = json.loads(answers.readline())
for name, limit in job["limits"].items():
    kind = getattr(resource, "RLIMIT_" + name)
    hard = resource.getrlimit(kind)[1]
    resource.setrlimit(kind, (limit, limit) if hard < 0 else (min(limit, hard),) * 2)
received = queue.Queue()


def listen():
    for line in answers:
        received.put(json.loads(line))
    os._exit(137)  # whoever started this is gone


threading.Thread(target=listen, daemon=True).start()
one_at_a_time = threading.Lock()


class ToolError(Exception):
    pass


def call(tool, args):
    with one_at_a_time:
        calls.write(json.dumps({"tool": tool, "args": args}) + "\n")
        calls.flush()
        answer = received.get()
    if "error" in answer:
        raise ToolError(answer["error"])
    return answer["text"]


def find(tool):
    if tool.startswith("__"):
        raise AttributeError(tool)
    return lambda **args: call(tool, args)


jarvis = types.ModuleType("jarvis")
jarvis.ToolError = ToolError
jarvis.__getattr__ = find
main = types.ModuleType("__main__")
main.jarvis = jarvis
sys.modules.update({"jarvis": jarvis, "__main__": main})
sys.argv = ["script.py"]
code = 0
try:
    linecache.cache["script.py"] = (len(job["code"]), None, job["code"].splitlines(True), "script.py")
    exec(compile(job["code"], "script.py", "exec"), main.__dict__)
except SystemExit as end:
    if end.code is not None:
        code = end.code if isinstance(end.code, int) else (print(end.code), 1)[1]
except BaseException as error:
    traceback.print_exception(type(error), error, error.__traceback__.tb_next)
    code = 1
for thread in threading.enumerate():
    if thread is not threading.main_thread() and not thread.daemon:
        thread.join()
atexit._run_exitfuncs()
sys.stdout.flush()
os._exit(code & 255)  # an ordinary end would wait for the thread that listens

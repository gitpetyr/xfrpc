"""Exercise the generated REALITY configuration with a real, supplied Xray binary.

Uses only local sockets, a local TLS 1.3 target, and ephemeral credentials.
python scripts/smoke_xray.py --binary dist/xfrpc.exe --xray /path/to/xray
"""
import argparse
import json
import os
import re
import signal
from pathlib import Path
import socket
import ssl
import subprocess
import tempfile
import threading
import time


def port():
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def load(path):
    return json.loads(path.read_text())


def save(path, value):
    path.write_text(json.dumps(value))


def serve(listener, tls=None):
    def handle(conn):
        try:
            if tls:
                conn = tls.wrap_socket(conn, server_side=True)
            with conn:
                while data := conn.recv(65536):
                    conn.sendall(data)
        except (OSError, ssl.SSLError):
            conn.close()
    while True:
        try:
            conn, _ = listener.accept()
        except OSError:
            return
        threading.Thread(target=handle, args=(conn,), daemon=True).start()


def main():
    p = argparse.ArgumentParser()
    p.add_argument("--binary", required=True)
    p.add_argument("--xray", required=True)
    args = p.parse_args()
    binary, xray = str(Path(args.binary).resolve()), str(Path(args.xray).resolve())
    flags = subprocess.CREATE_NO_WINDOW if os.name == "nt" else 0
    with tempfile.TemporaryDirectory(prefix="xfrpc-smoke-") as temp:
        root = Path(temp) / "config"
        target, echo = socket.socket(), socket.socket()
        target.bind(("127.0.0.1", 0)); target.listen()
        echo.bind(("127.0.0.1", 0)); echo.listen()
        subprocess.run([binary, "init", "-dir", str(root), "-host", "127.0.0.1",
                        "-reality-target", f"localhost:{target.getsockname()[1]}"],
                       check=True, creationflags=flags, capture_output=True)
        tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        tls.minimum_version = ssl.TLSVersion.TLSv1_3
        tls.load_cert_chain(root / "server.crt", root / "server.key")
        tls.set_alpn_protocols(["h2", "http/1.1"])
        threading.Thread(target=serve, args=(target, tls), daemon=True).start()
        threading.Thread(target=serve, args=(echo,), daemon=True).start()
        tunnel, web, mapped, inbound, socks = [port() for _ in range(5)]
        sc, cc = load(root / "server-reality.json"), load(root / "client-reality.json")
        sc.update(listen=f"127.0.0.1:{tunnel}", web=f"127.0.0.1:{web}", xray_binary=xray)
        sc["rules"][0].update(listen=f"127.0.0.1:{mapped}", service="echo")
        cc.update(server=f"127.0.0.1:{tunnel}", socks=f"127.0.0.1:{socks}",
                  services={"echo": f"127.0.0.1:{echo.getsockname()[1]}"}, xray_binary=xray)
        xs, xc = load(root / "xray-server.json"), load(root / "xray-client.json")
        xs["inbounds"][0]["port"] = inbound
        xs["inbounds"][0]["listen"] = "127.0.0.1"
        xs["outbounds"][0]["settings"]["redirect"] = cc["server"]
        xs["outbounds"][0]["settings"]["finalRules"][0]["port"] = str(tunnel)
        xc["inbounds"][0]["port"] = socks
        xc["outbounds"][0]["settings"]["vnext"][0]["port"] = inbound
        for name, cfg in [("server-reality", sc), ("client-reality", cc),
                          ("xray-server", xs), ("xray-client", xc)]:
            save(root / (name + ".json"), cfg)
        children, logs = [], []
        try:
            for mode, cfg in [("server", "server-reality"), ("client", "client-reality")]:
                log = open(Path(temp) / (mode + ".log"), "w+")
                logs.append(log)
                children.append(subprocess.Popen([binary, mode, "-config", str(root / (cfg + ".json"))],
                                stdout=log, stderr=log, creationflags=flags,
                                start_new_session=os.name != "nt"))
            def roundtrip():
                deadline = time.monotonic() + 25
                while True:
                    if any(c.poll() is not None for c in children):
                        raise RuntimeError("tunnel process exited")
                    try:
                        with socket.create_connection(("127.0.0.1", mapped), timeout=2) as conn:
                            conn.settimeout(5)
                            payload = b"REALITY reverse tunnel\x00" * 4096
                            conn.sendall(payload)
                            result = bytearray()
                            while len(result) < len(payload):
                                data = conn.recv(65536)
                                if not data:
                                    raise OSError("early EOF")
                                result.extend(data)
                            assert result == payload, "payload mismatch"
                            return
                    except OSError:
                        if time.monotonic() > deadline:
                            raise
                        time.sleep(0.25)
            roundtrip()
            # Terminate only this test's managed Xray and verify restart + tunnel reconnection.
            output = Path(logs[1].name).read_text(errors="replace")
            managed_pid = int(re.findall(r"Xray started pid=(\d+)", output)[-1])
            os.kill(managed_pid, signal.SIGTERM)
            time.sleep(0.5)
            roundtrip()
            print("PASS: REALITY / Vision payload, supervised Xray restart and tunnel reconnection")
        except Exception:
            for log in logs:
                log.flush(); log.seek(0); print(log.read())
            raise
        finally:
            for child in children:
                if os.name == "nt":
                    subprocess.run(["taskkill", "/PID", str(child.pid), "/T", "/F"],
                                   creationflags=flags, capture_output=True)
                else:
                    try:
                        os.killpg(child.pid, signal.SIGTERM)
                    except ProcessLookupError:
                        pass
                child.wait(timeout=10)
            for log in logs:
                log.close()
            target.close(); echo.close()


if __name__ == "__main__":
    main()

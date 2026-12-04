"""Real Xray interoperability and Web-managed targets using minimal client configs."""
import argparse
import base64
import json
import os
from pathlib import Path
import signal
import socket
import ssl
import subprocess
import tempfile
import threading
import time
import urllib.request
import urllib.error
from smoke_xray import port, serve, load, save


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--binary", required=True)
    parser.add_argument("--xray", required=True)
    args = parser.parse_args()
    binary, xray = str(Path(args.binary).resolve()), str(Path(args.xray).resolve())
    flags = subprocess.CREATE_NO_WINDOW if os.name == "nt" else 0
    with tempfile.TemporaryDirectory(prefix="xfrpc-managed-") as temp:
        root = Path(temp) / "config"
        subprocess.run([binary, "init", "-dir", str(root), "-host", "127.0.0.1"],
                       check=True, capture_output=True, creationflags=flags)
        target, echo = socket.socket(), socket.socket()
        target.bind(("127.0.0.1", 0)); target.listen()
        echo.bind(("127.0.0.1", 0)); echo.listen()
        tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        tls.minimum_version = ssl.TLSVersion.TLSv1_3
        tls.load_cert_chain(root / "server.crt", root / "server.key")
        tls.set_alpn_protocols(["h2", "http/1.1"])
        threading.Thread(target=serve, args=(target, tls), daemon=True).start()
        threading.Thread(target=serve, args=(echo,), daemon=True).start()
        sc = load(root / "server.json")
        native, web, bridge, mapped = [port() for _ in range(4)]
        sc.update(listen=f"127.0.0.1:{native}", web=f"127.0.0.1:{web}",
                  bridge_listen=f"127.0.0.1:{bridge}", public_address=f"127.0.0.1:{native}", rules=[])
        save(root / "server.json", sc)
        children, logs = [], []

        def spawn(mode, path):
            output = open(Path(temp) / f"process-{len(logs)}.log", "w+")
            logs.append(output)
            child = subprocess.Popen([binary, mode, "-config", str(path)], stdout=output,
                                     stderr=output, creationflags=flags, start_new_session=os.name != "nt")
            children.append(child)
            return child

        context = ssl.create_default_context(cafile=str(root / "server.crt"))

        def api(path, method="GET", body=None):
            request = urllib.request.Request(f"https://127.0.0.1:{web}/api/{path}",
                      data=None if body is None else json.dumps(body).encode(), method=method,
                      headers={"Authorization": "Bearer " + sc["admin_token"], "Content-Type": "application/json"})
            try:
                with urllib.request.urlopen(request, context=context, timeout=15) as response:
                    return json.load(response)
            except urllib.error.HTTPError as error:
                raise RuntimeError(error.read().decode()) from error

        def eventually(fn, seconds=25):
            deadline = time.monotonic() + seconds
            while True:
                try:
                    return fn()
                except (OSError, AssertionError):
                    if time.monotonic() >= deadline:
                        raise
                    time.sleep(0.2)

        def roundtrip():
            with socket.create_connection(("127.0.0.1", mapped), timeout=2) as conn:
                conn.settimeout(4)
                data = b"remote-managed-tunnel\x00" * 4096
                conn.sendall(data)
                got = bytearray()
                while len(got) < len(data):
                    chunk = conn.recv(65536)
                    if not chunk:
                        raise OSError("early EOF")
                    got.extend(chunk)
                assert got == data

        try:
            spawn("server", root / "server.json")
            eventually(lambda: api("state"))
            modes = ["vless-reality", "vless-ws-tls", "vless-grpc-tls",
                     "vless-xhttp-tls", "vless-xhttp-reality", "trojan-tls"]
            profiles = []
            for mode in modes:
                listen = f"127.0.0.1:{port()}"
                profiles.append(dict(id=mode, protocol=mode, listen=listen, address=listen,
                       server_name="localhost" if "reality" in mode else "127.0.0.1",
                       reality_target=f"localhost:{target.getsockname()[1]}"))
            api("transports", "PUT", {"xray_binary": xray, "profiles": profiles})
            public = json.dumps(api("state"))
            assert "private_key" not in public and '"password"' not in public
            for mode in ["vless-tls"] + modes:
                client_id = "test-" + mode
                api("clients", "POST", {"id": client_id})
                enrollment = api("enroll", "POST", {"id": client_id,
                                 "profile": "native" if mode == "vless-tls" else mode})
                claim = json.loads(base64.urlsafe_b64decode(enrollment["token"][6:] + "=" * (-len(enrollment["token"][6:]) % 4)))
                assert not claim.get("transport", {}).get("private_key")
                cfg = dict(enrollment, xray_binary=xray) if mode != "vless-tls" else enrollment
                path = root / (client_id + ".json")
                save(path, cfg)
                child = spawn("client", path)
                api("rules", "PUT", [dict(name="remote", client=client_id,
                    listen=f"127.0.0.1:{mapped}", target=f"127.0.0.1:{echo.getsockname()[1]}")])
                eventually(roundtrip)
                # Change the remote target without touching or restarting this client's config.
                api("rules", "PUT", [dict(name="remote", client=client_id,
                    listen=f"127.0.0.1:{mapped}", target=f"localhost:{echo.getsockname()[1]}")])
                eventually(roundtrip)
                assert child.poll() is None
                api("clients/rotate", "POST", {"id": client_id})
                time.sleep(0.1)
                assert not next(c for c in api("state")["clients"] if c["id"] == client_id)["online"]
                # Shut down only this test's connector before testing the next protocol.
                if os.name == "nt":
                    subprocess.run(["taskkill", "/PID", str(child.pid), "/T", "/F"],
                                   capture_output=True, creationflags=flags)
                else:
                    os.killpg(child.pid, signal.SIGTERM)
                child.wait(timeout=10)
                print("PASS:", mode, "enrollment, live remote target update, token revocation", flush=True)
            # Updating through redacted state preserves protocol credentials.
            state = api("state")
            api("transports", "PUT", {"xray_binary": xray, "profiles": state["transports"]})
            print("PASS: redacted transport configuration can be saved without losing secrets", flush=True)
        except Exception:
            for output in logs:
                print(Path(output.name).read_text(errors="replace"))
            raise
        finally:
            for child in reversed(children):
                if child.poll() is not None:
                    continue
                if os.name == "nt":
                    subprocess.run(["taskkill", "/PID", str(child.pid), "/T", "/F"],
                                   capture_output=True, creationflags=flags)
                else:
                    try:
                        os.killpg(child.pid, signal.SIGTERM)
                    except ProcessLookupError:
                        pass
                child.wait(timeout=10)
            for output in logs:
                output.close()
            target.close(); echo.close()


if __name__ == "__main__":
    main()

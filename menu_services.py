"""Go 菜单栏按需启动的本地服务，父进程关闭管道时退出。"""
from __future__ import annotations

import json
from pathlib import Path
import sys
from threading import Event, Thread

from src.dashboard_server import DEFAULT_DASHBOARD_PORT, create_dashboard_server
from src.local_project_sync import LocalProjectSync


def serve(auth_file: Path, store: Path, base_url: str, watch: bool) -> None:
    sync = LocalProjectSync(state_path=auth_file.with_name(".codex-global-state.json"), store_dir=store)
    stop = Event()
    watcher = Thread(target=sync.watch, args=(stop,), daemon=True)
    if watch:
        watcher.start()
    dashboard = None
    url = ""
    try:
        for line in sys.stdin:
            operation = line.strip()
            try:
                if operation == "dashboard":
                    if dashboard is None:
                        dashboard, url = create_dashboard_server(
                            host="127.0.0.1", port=DEFAULT_DASHBOARD_PORT,
                            auth_file=auth_file, store_dir=store, base_url=base_url,
                        )
                        Thread(target=dashboard.serve_forever, daemon=True).start()
                    reply = {"url": url}
                elif operation == "sync":
                    reply = {"changed": sync.sync_after_exit()}
                elif operation == "ready":
                    reply = {}
                else:
                    raise ValueError("未知的菜单操作")
            except Exception as exc:
                reply = {"error": str(exc)}
            print(json.dumps(reply), flush=True)
    finally:
        stop.set()
        if watch:
            watcher.join()
        if dashboard is not None:
            dashboard.shutdown()
            dashboard.server_close()


if __name__ == "__main__":
    serve(Path(sys.argv[1]), Path(sys.argv[2]), sys.argv[3], sys.argv[4] == "true")

"""Zero-dependency Python client for the SyncFault local HTTP API (`syncfault serve`)."""

from __future__ import annotations

import json
import urllib.error
import urllib.request
from typing import Any, Dict, List, Optional


class SyncFaultError(RuntimeError):
    """Raised when the SyncFault HTTP API returns a non-2xx status."""

    def __init__(self, status: int, message: str) -> None:
        super().__init__(f"syncfault HTTP {status}: {message}")
        self.status = status


class SyncFaultClient:
    """Thin client around `syncfault serve` (default http://127.0.0.1:8475)."""

    def __init__(self, base_url: str = "http://127.0.0.1:8475", timeout: float = 120.0) -> None:
        self.base_url = base_url.rstrip("/")
        self.timeout = timeout

    def _request(self, method: str, path: str, payload: Optional[Dict[str, Any]] = None) -> Dict[str, Any]:
        data = None
        headers = {}
        if payload is not None:
            data = json.dumps(payload).encode("utf-8")
            headers["Content-Type"] = "application/json"
        req = urllib.request.Request(self.base_url + path, data=data, headers=headers, method=method)
        try:
            with urllib.request.urlopen(req, timeout=self.timeout) as resp:
                return json.loads(resp.read().decode("utf-8"))
        except urllib.error.HTTPError as exc:
            raw = exc.read().decode("utf-8", errors="replace")
            try:
                msg = json.loads(raw).get("error", raw)
            except Exception:
                msg = raw
            raise SyncFaultError(exc.code, msg) from exc

    def health(self) -> Dict[str, Any]:
        return self._request("GET", "/v1/health")

    def catalog(self) -> Dict[str, Any]:
        return self._request("GET", "/v1/catalog")

    def run(
        self,
        *,
        adapter: str = "refgood",
        scenario_name: Optional[str] = None,
        scenario_yaml: Optional[str] = None,
        seed: int = 1,
        sync_cmd: Optional[str] = None,
    ) -> Dict[str, Any]:
        body: Dict[str, Any] = {"adapter": adapter, "seed": seed}
        if scenario_name:
            body["scenario_name"] = scenario_name
        if scenario_yaml:
            body["scenario_yaml"] = scenario_yaml
        if sync_cmd:
            body["sync_cmd"] = sync_cmd
        return self._request("POST", "/v1/runs", body)

    def verify(
        self,
        *,
        entries: List[Dict[str, Any]],
        side_a: Dict[str, str],
        side_b: Dict[str, str],
        remote: Optional[Dict[str, str]] = None,
        policy: str = "conflict_copy",
        converged: bool = True,
    ) -> Dict[str, Any]:
        return self._request(
            "POST",
            "/v1/verify",
            {
                "entries": entries,
                "side_a": side_a,
                "side_b": side_b,
                "remote": remote or {},
                "policy": policy,
                "converged": converged,
            },
        )

    def assert_clean(self, **kwargs: Any) -> Dict[str, Any]:
        """Run a scenario and raise AssertionError if the verdict is not CLEAN."""
        res = self.run(**kwargs)
        if res.get("verdict") != "CLEAN":
            raise AssertionError(
                f"syncfault {res.get('run_id')} failed: {res.get('verdict')} ({res.get('reason')})"
            )
        return res

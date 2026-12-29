"""Generate alert rules using catalog-resolved Prometheus names."""

from __future__ import annotations

import argparse
import json

from common import ROOT, catalog, write_or_check

OUT = ROOT / "alerts" / "polylens2otel.yaml"


def render() -> str:
    names = {metric["name"]: metric["prometheus"] for metric in catalog()["metrics"]}
    # A is the condition: Grafana treats a returned zero as Normal. Keep filtering out
    # healthy series, but return 1 for faults whose source gauge reports 0.
    rules = [
        (
            "polylens2otel-phone-api-disabled",
            f'{names["polyphone.api_state"]}{{state="api_disabled"}} == 1',
            "warning",
            "Phone management API is disabled",
            "Check whether the REST management API is enabled on {{ $labels.device_name }}.",
        ),
        (
            "polylens2otel-line-unregistered",
            f"1 - ({names['polyphone.line.registered']} == 0)",
            "critical",
            "A configured phone line is unregistered",
            "Check SIP registration for line {{ $labels.line }} on {{ $labels.device_name }} and check registrar reachability.",
        ),
        (
            "polylens2otel-collector-unavailable",
            f"1 - ({names['polylens2otel.collector.availability']} == 0)",
            "warning",
            "A collector run failed",
            "Check exporter logs for the failed {{ $labels.io_m7kni_exporter_collector_name }} collection and its upstream error.",
        ),
        (
            "polylens2otel-exporter-silent",
            f"absent({names['polylens2otel.build_info']})",
            "critical",
            "The exporter has stopped reporting metrics",
            "No exporter build samples reach Prometheus. Check that polylens2otel is running and can send OTLP metrics.",
        ),
    ]
    lines = [
        "apiVersion: 1",
        "groups:",
        "  - orgId: 1",
        "    name: polylens2otel",
        "    folder: polylens2otel",
        "    interval: 1m",
        "    rules:",
    ]
    for uid, expr, severity, summary, description in rules:
        lines.extend(
            [
                f"      - uid: {uid}",
                f"        title: {summary}",
                "        condition: A",
                "        for: 2m",
                "        noDataState: OK",
                "        execErrState: Error",
                "        labels:",
                "          pipeline: polylens2otel",
                f"          severity: {severity}",
                "          source: polylens2otel",
                "        annotations:",
                f"          summary: {summary}",
                f"          description: {json.dumps(description)}",
                "        data:",
                "          - refId: A",
                "            relativeTimeRange: {from: 300, to: 0}",
                "            datasourceUid: grafanacloud-prom",
                "            model:",
                "              datasource: {type: prometheus, uid: grafanacloud-prom}",
                "              editorMode: code",
                f"              expr: '{expr}'",
                "              instant: true",
                "              refId: A",
            ]
        )
    return "\n".join(lines) + "\n"


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("--check", action="store_true")
    args = parser.parse_args()
    write_or_check(OUT, render(), args.check)
    print("alert rules: 4 catalog-resolved expressions")


if __name__ == "__main__":
    main()

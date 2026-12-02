# Copyright 2026 Google LLC
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.
"""Unit tests for label_issue.py. Run: python3 -m unittest discover -s .ci -p 'label_issue_test.py'"""

import io
import json
import os
import tempfile
import unittest
import urllib.error
from unittest import mock

import label_issue

ALLOWED = {
    "type": ["type: bug", "type: cleanup", "type: feature request"],
    "priority": ["priority: p0", "priority: p1", "priority: p2", "priority: p3"],
    "product": ["product: postgres"],
}


def answer(type_, priority, product):
    return json.dumps({"type": type_, "priority": priority, "product": product})


class AllowedLabelsTest(unittest.TestCase):
    def test_repo_labels_file_has_all_groups(self):
        allowed = label_issue.allowed_labels()
        for group in label_issue.GROUPS:
            self.assertTrue(allowed[group])
            self.assertTrue(all(name.startswith(f"{group}: ") for name in allowed[group]))

    def test_reads_quoted_and_unquoted_names(self):
        allowed = self.parse("- name: 'type: bug'\n- name: \"priority: p0\"\n- name: product: x\n- name: duplicate\n")
        self.assertEqual(allowed, {"type": ["type: bug"], "priority": ["priority: p0"], "product": ["product: x"]})

    def test_exits_when_a_group_is_missing(self):
        with self.assertRaises(SystemExit):
            self.parse("- name: 'type: bug'\n- name: 'priority: p0'\n")

    def parse(self, text):
        with tempfile.NamedTemporaryFile("w", suffix=".yaml", delete=False) as f:
            f.write(text)
        self.addCleanup(os.unlink, f.name)
        with mock.patch.object(label_issue, "LABELS_FILE", f.name):
            return label_issue.allowed_labels()


class CheckedLabelsTest(unittest.TestCase):
    def test_returns_the_three_labels(self):
        text = answer("type: bug", "priority: p1", "product: postgres")
        self.assertEqual(
            label_issue.checked_labels(ALLOWED, text), ["type: bug", "priority: p1", "product: postgres"]
        )

    def test_none_means_no_product_label(self):
        text = answer("type: bug", "priority: p1", "none")
        self.assertEqual(label_issue.checked_labels(ALLOWED, text), ["type: bug", "priority: p1"])

    def test_rejects_anything_else(self):
        rejected = {
            "label not on the list": answer("tests: run", "priority: p1", "none"),
            "none for a group other than product": answer("none", "priority: p1", "none"),
            "value that is not a string": answer(["type: bug"], "priority: p1", "none"),
            "missing field": json.dumps({"type": "type: bug", "priority": "priority: p1"}),
            "extra field": json.dumps(
                {"type": "type: bug", "priority": "priority: p1", "product": "none", "status": "x"}
            ),
            "not an object": json.dumps(["type: bug"]),
            "not JSON": "type: bug",
        }
        for name, text in rejected.items():
            with self.subTest(name), self.assertRaises(ValueError):
                label_issue.checked_labels(ALLOWED, text)


class PlanTest(unittest.TestCase):
    def test_adds_everything_to_an_unlabelled_issue(self):
        proposed = ["priority: p1", "product: postgres", "type: bug"]
        add, remove, skipped = label_issue.plan([], proposed)
        self.assertEqual(add, ["type: bug", "priority: p1", "product: postgres"])
        self.assertEqual((remove, skipped), ([], []))

    def test_replaces_the_type_when_allowed(self):
        add, remove, skipped = label_issue.plan(
            ["type: feature request"], ["type: cleanup", "priority: p2"], replace_type=True
        )
        self.assertEqual(add, ["type: cleanup", "priority: p2"])
        self.assertEqual(remove, ["type: feature request"])
        self.assertEqual(skipped, [])

    def test_priority_follows_the_replaced_type(self):
        add, remove, _ = label_issue.plan(
            ["type: bug"], ["type: feature request", "priority: p3"], replace_type=True
        )
        self.assertEqual(add, ["type: feature request", "priority: p3"])
        self.assertEqual(remove, ["type: bug"])

    def test_keeps_the_type_by_default_and_skips_the_mismatched_priority(self):
        add, remove, skipped = label_issue.plan(
            ["type: feature request"], ["type: bug", "priority: p0", "product: postgres"]
        )
        self.assertEqual(add, ["product: postgres"])
        self.assertEqual(remove, [])
        self.assertEqual([label for label, _ in skipped], ["type: bug", "priority: p0"])

    def test_same_type_is_left_alone(self):
        add, remove, skipped = label_issue.plan(["type: bug"], ["type: bug", "priority: p1"], replace_type=True)
        self.assertEqual((add, remove), (["priority: p1"], []))
        self.assertEqual([label for label, _ in skipped], ["type: bug"])

    def test_never_replaces_priority_or_product(self):
        add, remove, skipped = label_issue.plan(
            ["type: bug", "priority: p0", "product: postgres"],
            ["type: bug", "priority: p1", "product: postgres"],
            replace_type=True,
        )
        self.assertEqual((add, remove), ([], []))
        self.assertEqual(len(skipped), 3)

    def test_bug_never_gets_p2_or_p3(self):
        for priority in ("priority: p2", "priority: p3"):
            with self.subTest(priority):
                add, _, skipped = label_issue.plan([], ["type: bug", priority])
                self.assertEqual(add, ["type: bug"])
                self.assertEqual([label for label, _ in skipped], [priority])


class ApplyTest(unittest.TestCase):
    def test_only_the_first_run_for_a_new_issue_may_replace_the_type(self):
        runs = [
            ({"GITHUB_EVENT_NAME": "issues", "GITHUB_RUN_ATTEMPT": "1"}, True),
            ({"GITHUB_EVENT_NAME": "issues", "GITHUB_RUN_ATTEMPT": "2"}, False),  # a re-run
            ({"GITHUB_EVENT_NAME": "workflow_dispatch", "GITHUB_RUN_ATTEMPT": "1"}, False),
            ({}, False),  # outside GitHub Actions
        ]
        args = mock.Mock(issue=7, labels='["type: cleanup"]')
        existing = [{"name": "type: feature request"}]
        for env, replace_type in runs:
            with (
                self.subTest(env),
                mock.patch.dict(os.environ, env, clear=True),
                mock.patch.object(label_issue, "github", return_value=existing) as github,
                mock.patch.object(label_issue, "plan", return_value=([], [], [])) as plan,
                mock.patch.object(label_issue, "report"),
            ):
                label_issue.apply(args)
                plan.assert_called_once_with(
                    ["type: feature request"], ["type: cleanup"], replace_type=replace_type
                )
                github.assert_called_once()  # DRY_RUN is unset, so only the read happens.

    def test_removes_before_adding_when_dry_run_is_false(self):
        env = {"GITHUB_EVENT_NAME": "issues", "GITHUB_RUN_ATTEMPT": "1", "DRY_RUN": "false"}
        args = mock.Mock(issue=7, labels='["type: cleanup", "priority: p2"]')
        existing = [{"name": "type: feature request"}]
        with (
            mock.patch.dict(os.environ, env, clear=True),
            mock.patch.object(label_issue, "github", side_effect=[existing, [], []]) as github,
            mock.patch.object(label_issue, "report") as report,
        ):
            label_issue.apply(args)
            self.assertEqual(
                github.call_args_list,
                [
                    mock.call("GET", "issues/7/labels?per_page=100"),
                    mock.call("DELETE", "issues/7/labels/type%3A%20feature%20request"),
                    mock.call("POST", "issues/7/labels", {"labels": ["type: cleanup", "priority: p2"]}),
                ],
            )
            report.assert_called_once_with(
                [
                    "- added: `type: cleanup`, `priority: p2`",
                    "- removed: `type: feature request`",
                ]
            )

    def test_retry_recovers_after_post_failure_following_delete(self):
        args = mock.Mock(issue=7, labels='["type: feature request", "priority: p3"]')
        labels = ["type: bug"]

        def fake_github(method, path, body=None):
            if method == "GET":
                return [{"name": name} for name in labels]
            if method == "DELETE":
                labels.remove("type: bug")
                return []
            if method == "POST":
                if os.environ.get("GITHUB_RUN_ATTEMPT") == "1":
                    raise OSError("transient error")
                labels.extend(body["labels"])
                return []
            raise AssertionError(f"unexpected call: {method} {path}")

        with (
            mock.patch.object(label_issue, "github", side_effect=fake_github),
            mock.patch.object(label_issue, "report"),
        ):
            env1 = {"GITHUB_EVENT_NAME": "issues", "GITHUB_RUN_ATTEMPT": "1", "DRY_RUN": "false"}
            with mock.patch.dict(os.environ, env1, clear=True), self.assertRaises(OSError):
                label_issue.apply(args)
            self.assertEqual(labels, [])

            env2 = {"GITHUB_EVENT_NAME": "issues", "GITHUB_RUN_ATTEMPT": "2", "DRY_RUN": "false"}
            with mock.patch.dict(os.environ, env2, clear=True):
                label_issue.apply(args)
            self.assertEqual(labels, ["type: feature request", "priority: p3"])

    def test_dry_run_skips_writes_and_reports_planned_add_and_remove(self):
        env = {"GITHUB_EVENT_NAME": "issues", "GITHUB_RUN_ATTEMPT": "1", "DRY_RUN": "true"}
        args = mock.Mock(issue=7, labels='["type: cleanup", "priority: p2"]')
        existing = [{"name": "type: feature request"}]
        with (
            mock.patch.dict(os.environ, env, clear=True),
            mock.patch.object(label_issue, "github", return_value=existing) as github,
            mock.patch.object(label_issue, "report") as report,
        ):
            label_issue.apply(args)
            github.assert_called_once_with("GET", "issues/7/labels?per_page=100")
            report.assert_called_once_with(
                [
                    "- [dry-run] would add: `type: cleanup`, `priority: p2`",
                    "- [dry-run] would remove: `type: feature request`",
                ]
            )

    def test_skips_post_and_delete_when_nothing_changes(self):
        env = {"GITHUB_EVENT_NAME": "issues", "GITHUB_RUN_ATTEMPT": "1", "DRY_RUN": "false"}
        args = mock.Mock(issue=7, labels='["type: bug"]')
        existing = [{"name": "type: bug"}]
        with (
            mock.patch.dict(os.environ, env, clear=True),
            mock.patch.object(label_issue, "github", return_value=existing) as github,
            mock.patch.object(label_issue, "report") as report,
        ):
            label_issue.apply(args)
            github.assert_called_once_with("GET", "issues/7/labels?per_page=100")
            report.assert_called_once_with(
                [
                    "- `type: bug` not added: the issue already has it",
                    "- added: (none)",
                ]
            )


class SendTest(unittest.TestCase):
    def fake_response(self, payload):
        body = io.BytesIO(json.dumps(payload).encode("utf-8"))
        response = mock.MagicMock()
        response.__enter__.return_value = body
        return response

    def test_retries_once_on_transient_transport_error(self):
        for err in (TimeoutError("The read operation timed out"), ConnectionResetError("reset by peer")):
            with self.subTest(type(err).__name__):
                opener = mock.Mock()
                opener.open.side_effect = [err, self.fake_response({"ok": True})]
                with (
                    mock.patch.object(label_issue.urllib.request, "build_opener", return_value=opener),
                    mock.patch.object(label_issue.time, "sleep") as sleep,
                ):
                    result = label_issue.send("POST", "https://example.test/api", {}, {"a": 1})
                self.assertEqual(result, {"ok": True})
                self.assertEqual(opener.open.call_count, 2)
                for call in opener.open.call_args_list:
                    self.assertEqual(call.kwargs["timeout"], label_issue.REQUEST_TIMEOUT_SECONDS)
                sleep.assert_called_once_with(label_issue.RETRY_DELAY_SECONDS)

    def test_retries_once_on_transient_http_error(self):
        for code in (429, 503):
            with self.subTest(code):
                err = urllib.error.HTTPError("https://example.test/api", code, "transient", {}, io.BytesIO(b"busy"))
                opener = mock.Mock()
                opener.open.side_effect = [err, self.fake_response({"ok": True})]
                with (
                    mock.patch.object(label_issue.urllib.request, "build_opener", return_value=opener),
                    mock.patch.object(label_issue.time, "sleep") as sleep,
                ):
                    self.assertEqual(label_issue.send("POST", "https://example.test/api", {}), {"ok": True})
                self.assertEqual(opener.open.call_count, 2)
                sleep.assert_called_once_with(label_issue.RETRY_DELAY_SECONDS)

    def test_does_not_retry_non_retryable_http_error(self):
        for code in (400, 403, 404):
            with self.subTest(code):
                err = urllib.error.HTTPError("https://example.test/api", code, "client error", {}, io.BytesIO(b"bad"))
                self.addCleanup(err.close)
                opener = mock.Mock()
                opener.open.side_effect = err
                with (
                    mock.patch.object(label_issue.urllib.request, "build_opener", return_value=opener),
                    mock.patch.object(label_issue.time, "sleep") as sleep,
                    self.assertRaises(urllib.error.HTTPError),
                ):
                    label_issue.send("POST", "https://example.test/api", {})
                self.assertEqual(opener.open.call_count, 1)
                sleep.assert_not_called()

    def test_raises_after_exhausting_retry(self):
        opener = mock.Mock()
        opener.open.side_effect = [TimeoutError("first"), TimeoutError("second")]
        with (
            mock.patch.object(label_issue.urllib.request, "build_opener", return_value=opener),
            mock.patch.object(label_issue.time, "sleep") as sleep,
            self.assertRaises(TimeoutError),
        ):
            label_issue.send("POST", "https://example.test/api", {})
        self.assertEqual(opener.open.call_count, 2)
        sleep.assert_called_once_with(label_issue.RETRY_DELAY_SECONDS)


if __name__ == "__main__":
    unittest.main()

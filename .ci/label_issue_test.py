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

    def test_triggers_reassignment_when_mapped_product_label_added_on_new_issue(self):
        env = {"GITHUB_EVENT_NAME": "issues", "GITHUB_RUN_ATTEMPT": "1", "DRY_RUN": "false"}
        args = mock.Mock(issue=7, labels='["type: bug", "priority: p1", "product: bigquery"]')
        existing = [{"name": "type: bug"}]
        with (
            mock.patch.dict(os.environ, env, clear=True),
            mock.patch.object(label_issue, "github", side_effect=[existing, []]),
            mock.patch.object(
                label_issue, "blunderbuss_issue_config", return_value=({"core1"}, {"product: bigquery"})
            ),
            mock.patch.object(
                label_issue,
                "reassign_with_blunderbuss",
                return_value="- reassigned from `core1` to `bq1` via `blunderbuss: assign`",
            ) as reassign,
            mock.patch.object(label_issue, "report") as report,
        ):
            label_issue.apply(args)
            reassign.assert_called_once_with(7, {"core1"})
            report.assert_called_once_with(
                [
                    "- `type: bug` not added: the issue already has it",
                    "- added: `priority: p1`, `product: bigquery`",
                    "- reassigned from `core1` to `bq1` via `blunderbuss: assign`",
                ]
            )

    def test_skips_reassignment_for_unmapped_product_or_workflow_dispatch(self):
        cases = [
            (
                "unmapped product",
                {"GITHUB_EVENT_NAME": "issues", "GITHUB_RUN_ATTEMPT": "1", "DRY_RUN": "false"},
                '["product: sqlite"]',
            ),
            (
                "manual workflow_dispatch",
                {"GITHUB_EVENT_NAME": "workflow_dispatch", "GITHUB_RUN_ATTEMPT": "1", "DRY_RUN": "false"},
                '["product: bigquery"]',
            ),
        ]
        for name, env, labels_json in cases:
            with (
                self.subTest(name),
                mock.patch.dict(os.environ, env, clear=True),
                mock.patch.object(label_issue, "github", side_effect=[[], []]),
                mock.patch.object(
                    label_issue, "blunderbuss_issue_config", return_value=({"core1"}, {"product: bigquery"})
                ),
                mock.patch.object(label_issue, "reassign_with_blunderbuss") as reassign,
                mock.patch.object(label_issue, "report"),
            ):
                label_issue.apply(mock.Mock(issue=7, labels=labels_json))
                reassign.assert_not_called()

    def test_dry_run_logs_reassignment_without_writes(self):
        env = {"GITHUB_EVENT_NAME": "issues", "GITHUB_RUN_ATTEMPT": "1", "DRY_RUN": "true"}
        args = mock.Mock(issue=7, labels='["product: bigquery"]')
        with (
            mock.patch.dict(os.environ, env, clear=True),
            mock.patch.object(label_issue, "github", return_value=[]) as github,
            mock.patch.object(
                label_issue, "blunderbuss_issue_config", return_value=({"core1"}, {"product: bigquery"})
            ),
            mock.patch.object(label_issue, "reassign_with_blunderbuss") as reassign,
            mock.patch.object(label_issue, "report") as report,
        ):
            label_issue.apply(args)
            github.assert_called_once_with("GET", "issues/7/labels?per_page=100")
            reassign.assert_not_called()
            report.assert_called_once_with(
                [
                    "- [dry-run] would add: `product: bigquery`",
                    "- [dry-run] would trigger `blunderbuss: assign` for `product: bigquery`",
                ]
            )

    def test_reassignment_error_does_not_fail_apply(self):
        env = {"GITHUB_EVENT_NAME": "issues", "GITHUB_RUN_ATTEMPT": "1", "DRY_RUN": "false"}
        args = mock.Mock(issue=7, labels='["product: bigquery"]')
        with (
            mock.patch.dict(os.environ, env, clear=True),
            mock.patch.object(label_issue, "github", side_effect=[[], []]),
            mock.patch.object(
                label_issue, "blunderbuss_issue_config", return_value=({"core1"}, {"product: bigquery"})
            ),
            mock.patch.object(label_issue, "reassign_with_blunderbuss", side_effect=OSError("api timeout")),
            mock.patch.object(label_issue, "report") as report,
        ):
            label_issue.apply(args)
            report.assert_called_once_with(
                [
                    "- added: `product: bigquery`",
                    "- reassignment skipped after error: api timeout",
                ]
            )


class BlunderbussConfigTest(unittest.TestCase):
    def test_repo_blunderbuss_file_has_fallbacks_and_product_rules(self):
        fallback, mapped = label_issue.blunderbuss_issue_config()
        self.assertTrue(fallback)
        self.assertIn("product: bigquery", mapped)
        self.assertNotIn("product: sqlite", mapped)

    def test_parses_sections_and_ignores_prs_and_empty_targets(self):
        text = """\
# comment
assign_issues:
  - core1
  - 'core2' # inline comment
assign_issues_by:
  - labels:
    - 'product: bigquery'
    - "product: postgres"
    to:
    - 'googleapis/team-a'
  - labels:
    - 'product: empty'
    to: []
  - to:
    - 'googleapis/team-b'
    labels:
    - 'product: reversed'
assign_prs:
  - pr_only
assign_prs_by:
  - labels:
    - 'product: pr-only'
    to:
    - 'googleapis/pr-team'
"""
        with tempfile.NamedTemporaryFile("w", suffix=".yml", delete=False) as f:
            f.write(text)
        self.addCleanup(os.unlink, f.name)
        with mock.patch.object(label_issue, "BLUNDERBUSS_FILE", f.name):
            fallback, mapped = label_issue.blunderbuss_issue_config()
        self.assertEqual(fallback, {"core1", "core2"})
        self.assertEqual(mapped, {"product: bigquery", "product: postgres", "product: reversed"})

    def test_missing_file_returns_empty(self):
        with mock.patch.object(label_issue, "BLUNDERBUSS_FILE", "/nonexistent/blunderbuss.yml"):
            self.assertEqual(label_issue.blunderbuss_issue_config(), (set(), set()))


class ReassignWithBlunderbussTest(unittest.TestCase):
    def issue_payload(self, assignees, labels=(), state="open"):
        return {
            "state": state,
            "assignees": [{"login": login} for login in assignees],
            "labels": [{"name": name} for name in labels],
        }

    def assigned_event(self, assignee, assigner):
        return {
            "event": "assigned",
            "actor": {"login": assignee},
            "assignee": {"login": assignee},
            "assigner": {"login": assigner},
        }

    def test_reassigns_when_blunderbuss_adds_product_owner(self):
        responses = [
            self.issue_payload(["core1"], labels=["product: bigquery"]),
            [self.assigned_event("core1", label_issue.BLUNDERBUSS_BOT)],
            [],  # POST blunderbuss: assign
            self.issue_payload(["core1"], labels=["product: bigquery", label_issue.BLUNDERBUSS_ASSIGN_LABEL]),
            self.issue_payload(["core1"], labels=["product: bigquery"]),  # label removed, assign still in flight
            self.issue_payload(["core1", "bq1"], labels=["product: bigquery"]),
            {},  # DELETE assignees
        ]
        clock = iter([0, 3, 6, 9])
        with (
            mock.patch.object(label_issue, "github", side_effect=responses) as github,
            mock.patch.object(label_issue.time, "sleep"),
            mock.patch.object(label_issue.time, "monotonic", side_effect=clock),
        ):
            note = label_issue.reassign_with_blunderbuss(4837, {"core1"})
        self.assertEqual(note, "- reassigned from `core1` to `bq1` via `blunderbuss: assign`")
        self.assertEqual(
            github.call_args_list[-1],
            mock.call("DELETE", "issues/4837/assignees", {"assignees": ["core1"]}),
        )

    def test_keeps_fallback_assignee_when_team_is_empty(self):
        responses = [
            self.issue_payload(["core1"], labels=["product: dataproc"]),
            [self.assigned_event("core1", label_issue.BLUNDERBUSS_BOT)],
            [],  # POST blunderbuss: assign
            self.issue_payload(["core1"], labels=["product: dataproc"]),  # label removed, no new assignee
            self.issue_payload(["core1"], labels=["product: dataproc"]),
            self.issue_payload(["core1"], labels=["product: dataproc"]),
        ]
        clock = iter([0, 3, 6, 9])
        with (
            mock.patch.object(label_issue, "github", side_effect=responses) as github,
            mock.patch.object(label_issue.time, "sleep"),
            mock.patch.object(label_issue.time, "monotonic", side_effect=clock),
        ):
            note = label_issue.reassign_with_blunderbuss(4837, {"core1"})
        self.assertEqual(note, "- kept `core1` assigned (Blunderbuss did not add a product-team assignee)")
        self.assertTrue(all(call.args[0] != "DELETE" for call in github.call_args_list), github.call_args_list)

    def test_cleans_up_label_and_keeps_fallback_when_bot_times_out(self):
        responses = [
            self.issue_payload(["core1"], labels=["product: bigquery"]),
            [self.assigned_event("core1", label_issue.BLUNDERBUSS_BOT)],
            [],  # POST blunderbuss: assign
            self.issue_payload(["core1"], labels=["product: bigquery", label_issue.BLUNDERBUSS_ASSIGN_LABEL]),
            [],  # DELETE blunderbuss: assign
        ]
        clock = iter([0, 30])
        with (
            mock.patch.object(label_issue, "github", side_effect=responses) as github,
            mock.patch.object(label_issue.time, "sleep"),
            mock.patch.object(label_issue.time, "monotonic", side_effect=clock),
        ):
            note = label_issue.reassign_with_blunderbuss(4837, {"core1"})
        self.assertEqual(note, "- kept `core1` assigned (Blunderbuss did not add a product-team assignee)")
        self.assertEqual(
            github.call_args_list[-1],
            mock.call("DELETE", "issues/4837/labels/blunderbuss%3A%20assign"),
        )

    def test_ignores_404_when_cleaning_up_label_on_timeout(self):
        not_found = urllib.error.HTTPError("https://example.test", 404, "not found", {}, io.BytesIO(b""))
        responses = [
            self.issue_payload(["core1"], labels=["product: bigquery"]),
            [self.assigned_event("core1", label_issue.BLUNDERBUSS_BOT)],
            [],
            self.issue_payload(["core1"], labels=["product: bigquery", label_issue.BLUNDERBUSS_ASSIGN_LABEL]),
            not_found,
        ]
        with (
            mock.patch.object(label_issue, "github", side_effect=responses),
            mock.patch.object(label_issue.time, "sleep"),
            mock.patch.object(label_issue.time, "monotonic", side_effect=iter([0, 30])),
        ):
            note = label_issue.reassign_with_blunderbuss(4837, {"core1"})
        self.assertEqual(note, "- kept `core1` assigned (Blunderbuss did not add a product-team assignee)")

    def test_skips_when_not_a_bot_assigned_fallback_assignee(self):
        cases = [
            ("closed issue", self.issue_payload(["core1"], state="closed"), None),
            ("label already present", self.issue_payload(["core1"], labels=[label_issue.BLUNDERBUSS_ASSIGN_LABEL]), None),
            ("unassigned", self.issue_payload([]), None),
            ("multiple assignees", self.issue_payload(["core1", "bq1"]), None),
            ("non-fallback assignee", self.issue_payload(["bq1"]), None),
            ("human assigned", self.issue_payload(["core1"]), [self.assigned_event("core1", "human")]),
            (
                "human reassigned after bot",
                self.issue_payload(["core1"]),
                [
                    self.assigned_event("core1", label_issue.BLUNDERBUSS_BOT),
                    self.assigned_event("core1", "human"),
                ],
            ),
        ]
        for name, issue, events in cases:
            responses = [issue] if events is None else [issue, events]
            with (
                self.subTest(name),
                mock.patch.object(label_issue, "github", side_effect=responses) as github,
            ):
                self.assertIsNone(label_issue.reassign_with_blunderbuss(4837, {"core1"}))
                self.assertTrue(all(call.args[0] == "GET" for call in github.call_args_list))

    def test_stops_without_deleting_if_fallback_assignee_removed_mid_poll(self):
        responses = [
            self.issue_payload(["core1"], labels=["product: bigquery"]),
            [self.assigned_event("core1", label_issue.BLUNDERBUSS_BOT)],
            [],
            self.issue_payload(["bq1"], labels=["product: bigquery"]),
        ]
        with (
            mock.patch.object(label_issue, "github", side_effect=responses) as github,
            mock.patch.object(label_issue.time, "sleep"),
            mock.patch.object(label_issue.time, "monotonic", side_effect=iter([0, 3])),
        ):
            note = label_issue.reassign_with_blunderbuss(4837, {"core1"})
        self.assertEqual(note, "- assignee `core1` changed while waiting for Blunderbuss; left as-is")
        self.assertTrue(all(call.args[0] != "DELETE" for call in github.call_args_list))

    def test_waits_for_label_removal_before_unassigning(self):
        responses = [
            self.issue_payload(["core1"], labels=["product: bigquery"]),
            [self.assigned_event("core1", label_issue.BLUNDERBUSS_BOT)],
            [],
            # Human adds another assignee while blunderbuss: assign is still pending.
            self.issue_payload(["core1", "bq1"], labels=["product: bigquery", label_issue.BLUNDERBUSS_ASSIGN_LABEL]),
            self.issue_payload(["core1", "bq1"], labels=["product: bigquery"]),
            {},
        ]
        with (
            mock.patch.object(label_issue, "github", side_effect=responses) as github,
            mock.patch.object(label_issue.time, "sleep"),
            mock.patch.object(label_issue.time, "monotonic", side_effect=iter([0, 3, 6])),
        ):
            note = label_issue.reassign_with_blunderbuss(4837, {"core1"})
        self.assertEqual(note, "- reassigned from `core1` to `bq1` via `blunderbuss: assign`")
        self.assertEqual(len(github.call_args_list), 6)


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


def findings(**changes):
    """Returns triage findings with nothing found, plus the given changes."""
    return {
        "duplicate_confidence": "none",
        "related_issues": [],
        "needs_info_confidence": "none",
        "missing_info": [],
        **changes,
    }


def reported_bug(**changes):
    """Returns an open bug from someone outside the project, plus the given changes."""
    return {
        "number": 50,
        "state": "open",
        "user": {"type": "User", "login": "reporter"},
        "author_association": "NONE",
        "labels": [{"name": "type: bug"}],
        **changes,
    }


class FetchCandidatesTest(unittest.TestCase):
    def test_excerpt_drops_comments_and_link_targets(self):
        text = "See <!-- ignore\nthis --> [the docs](https://example.com/x)\n  and   retry"
        self.assertEqual(label_issue.excerpt(text, 100), "See the docs and retry")
        self.assertEqual(label_issue.excerpt("abcdef", 3), "abc")
        self.assertEqual(label_issue.excerpt(None, 3), "")

    def test_excerpt_leaves_unclosed_comments_and_links(self):
        self.assertEqual(label_issue.excerpt("a <!-- b", 100), "a <!-- b")
        self.assertEqual(label_issue.excerpt("a <!-- b --> c <!-- d", 100), "a c <!-- d")
        self.assertEqual(label_issue.excerpt("see [the docs](https://x", 100), "see [the docs](https://x")
        # Bodies at GitHub's size limit. With a pattern that rescans, each takes seconds.
        size = 65536
        for unit in ("[", "<!--", "[](", "[a]("):
            with self.subTest(unit=unit):
                body = unit * (size // len(unit))
                self.assertEqual(label_issue.excerpt(body, 8), body[:8])

    def test_search_reads_pages_until_the_last_page(self):
        pages = [{"items": [{"number": n} for n in range(100)]}, {"items": [{"number": n} for n in range(30)]}]
        with mock.patch.object(label_issue, "send", side_effect=pages) as send:
            self.assertEqual(len(label_issue.search_issues("is:open")), 130)
        self.assertEqual([call.args[1].rsplit("&page=", 1)[1] for call in send.call_args_list], ["1", "2"])

    def test_search_stops_at_the_most_the_search_api_returns(self):
        full_page = {"items": [{"number": n} for n in range(100)]}
        with mock.patch.object(label_issue, "send", return_value=full_page) as send:
            self.assertEqual(len(label_issue.search_issues("is:open")), 1000)
        self.assertEqual(send.call_count, 10)

    def test_snippet_skips_the_template_sections_that_say_little(self):
        body = (
            "### Prerequisites\n\n- [x] I've searched the current open issues\n\n### Toolbox version\n\n1.2.0\n\n"
            "### Environment\n\n1. OS: Linux\n\n### Client\n\nADK\n\n### Expected Behavior\n\nRows come back.\n\n"
            "### Current Behavior\n\nIt fails with a timeout.\n"
        )
        found = [{"number": 3, "state": "open", "title": "t", "body": body, "user": {"type": "User"}}]
        with mock.patch.object(label_issue, "search_issues", side_effect=[found, []]):
            self.assertEqual(label_issue.fetch_candidates(7)[0]["snippet"], "Rows come back. It fails with a timeout.")

    def test_keeps_older_issues_opened_by_people(self):
        def found(number, **changes):
            return {
                "number": number,
                "state": "open",
                "title": f"title {number}",
                "body": None,
                "user": {"type": "User"},
                **changes,
            }

        open_issues = [found(7), found(9), found(5, user={"type": "Bot"}), found(4, pull_request={}), found(3)]
        closed_issues = [found(2, state="closed", body="fixed in [#1](https://example.com)")]
        with mock.patch.object(label_issue, "search_issues", side_effect=[open_issues, closed_issues]) as search:
            candidates = label_issue.fetch_candidates(7)
        self.assertEqual(
            candidates,
            [
                {"number": 3, "state": "open", "title": "title 3", "snippet": ""},
                {"number": 2, "state": "closed", "title": "title 2", "snippet": "fixed in #1"},
            ],
        )
        open_query, closed_query = (call.args[0] for call in search.call_args_list)
        self.assertEqual(open_query, f"repo:{label_issue.REPO} is:issue is:open")
        self.assertRegex(closed_query, r" is:issue is:closed closed:>=\d{4}-\d{2}-\d{2}$")


class TriageRequestTest(unittest.TestCase):
    def related_schema(self, candidates):
        request = label_issue.build_triage_request({"title": "t", "body": "b"}, candidates)
        return request["generationConfig"]["responseFormat"]["text"]["schema"]["properties"]["related_issues"]

    def test_related_issues_are_a_short_list_of_strings(self):
        self.assertEqual(
            self.related_schema([{"number": 10}, {"number": 12}]),
            {"type": "array", "maxItems": 3, "items": {"type": "string"}},
        )

    def test_no_candidates_means_no_related_issues(self):
        self.assertEqual(self.related_schema([]), {"type": "array", "maxItems": 0, "items": {"type": "string"}})

    def test_sends_the_issue_and_the_candidates_as_data(self):
        issue, candidates = {"title": "t", "body": "b"}, [{"number": 10, "title": "older"}]
        request = label_issue.build_triage_request(issue, candidates)
        self.assertEqual(request["system_instruction"]["parts"][0]["text"], label_issue.TRIAGE_INSTRUCTIONS)
        self.assertEqual(
            json.loads(request["contents"][0]["parts"][0]["text"]), {"issue": issue, "candidates": candidates}
        )


class CheckedTriageTest(unittest.TestCase):
    def test_returns_the_findings_without_repeats(self):
        text = json.dumps(
            findings(
                duplicate_confidence="high",
                related_issues=["12", "12", "10"],
                needs_info_confidence="high",
                missing_info=["repro_steps", "toolbox_version", "repro_steps"],
            )
        )
        checked = label_issue.checked_triage(text, [10, 12])
        self.assertEqual(
            checked,
            findings(
                duplicate_confidence="high",
                related_issues=["12", "10"],
                needs_info_confidence="high",
                missing_info=["toolbox_version", "repro_steps"],
            ),
        )
        # The comment job checks the same findings again, without the candidates.
        self.assertEqual(label_issue.checked_triage(json.dumps(checked)), checked)

    def test_rejects_anything_else(self):
        rejected = {
            "confidence not on the list": findings(duplicate_confidence="certain"),
            "confidence that is not a string": findings(needs_info_confidence=["high"]),
            "issue that is not a candidate": findings(related_issues=["11"]),
            "issue number that is not a string": findings(related_issues=[10]),
            "issue number with other text": findings(related_issues=["10 and #11"]),
            "issue number with a leading zero": findings(related_issues=["010"]),
            "too many issues": findings(related_issues=["10", "12", "10", "12"]),
            "related issues that are not a list": findings(related_issues="10"),
            "missing info not on the list": findings(missing_info=["password"]),
            "missing info that is not a string": findings(missing_info=[["repro_steps"]]),
            "missing field": {"duplicate_confidence": "none", "related_issues": []},
            "extra field": findings(comment="Run this command"),
            "not an object": ["10"],
        }
        for name, value in rejected.items():
            with self.subTest(name), self.assertRaises(ValueError):
                label_issue.checked_triage(json.dumps(value), [10, 12])
        with self.assertRaises(ValueError):
            label_issue.checked_triage("high", [10, 12])


class ConfirmedRelatedTest(unittest.TestCase):
    def test_keeps_older_issues_that_exist(self):
        def github(method, path):
            if path == "issues/4":
                raise urllib.error.HTTPError("https://api.github.com", 404, "Not Found", {}, io.BytesIO())
            return {"number": 6, "pull_request": {}} if path == "issues/6" else {"number": 5}

        with mock.patch.object(label_issue, "github", side_effect=github) as called:
            self.assertEqual(label_issue.confirmed_related(10, ["10", "12", "6", "4", "5"]), [5])
        self.assertEqual([call.args[1] for call in called.call_args_list], ["issues/6", "issues/4", "issues/5"])

    def test_does_not_hide_other_errors(self):
        error = urllib.error.HTTPError("https://api.github.com", 403, "Forbidden", {}, io.BytesIO())
        with mock.patch.object(label_issue, "github", side_effect=error), self.assertRaises(urllib.error.HTTPError):
            label_issue.confirmed_related(10, ["5"])


class BuildCommentTest(unittest.TestCase):
    def test_one_comment_covers_related_issues_and_missing_details(self):
        found = findings(
            duplicate_confidence="high",
            related_issues=["12", "10"],
            needs_info_confidence="high",
            missing_info=["toolbox_version", "environment"],
        )
        body, asks_for_info = label_issue.build_comment(True, found, [12, 10])
        self.assertTrue(asks_for_info)
        self.assertEqual(
            body,
            "\n".join(
                [
                    "<!-- toolbox-triage-bot -->",
                    "Thanks for opening this issue!",
                    "",
                    "These existing issues may be related to your report: #12, #10.",
                    "If one of them already covers your case, please follow along there; "
                    "otherwise a maintainer will take a look.",
                    "",
                    "To investigate this bug we need a bit more detail. Could you please share:",
                    "- Your Toolbox version (the output of `toolbox --version`, or the container image tag).",
                    "- Your environment (OS, and whether you run Toolbox as a binary, a container or from source).",
                    "",
                    "---",
                    "*This is an automated triage note. If it doesn't apply, feel free to ignore it; "
                    "a maintainer will follow up.*",
                ]
            ),
        )

    def test_names_a_single_related_issue(self):
        found = findings(duplicate_confidence="high", related_issues=["12"])
        body, asks_for_info = label_issue.build_comment(False, found, [12])
        self.assertFalse(asks_for_info)
        self.assertIn("This existing issue may be related to your report: #12.\nIf it already covers", body)

    def test_no_comment_below_high_confidence(self):
        uncertain = [
            findings(duplicate_confidence="possible", related_issues=["12"]),
            findings(needs_info_confidence="possible", missing_info=["repro_steps", "error_or_logs"]),
        ]
        for found in uncertain:
            with self.subTest(found):
                self.assertEqual(label_issue.build_comment(True, found, [12]), (None, False))

    def test_no_comment_when_no_related_issue_was_confirmed(self):
        found = findings(duplicate_confidence="high", related_issues=["12"])
        self.assertEqual(label_issue.build_comment(True, found, []), (None, False))

    def test_asks_for_one_detail_only_when_it_is_critical(self):
        optional = findings(needs_info_confidence="high", missing_info=["environment"])
        self.assertEqual(label_issue.build_comment(True, optional, []), (None, False))
        critical = findings(needs_info_confidence="high", missing_info=["repro_steps"])
        body, asks_for_info = label_issue.build_comment(True, critical, [])
        self.assertTrue(asks_for_info)
        self.assertIn("\n- Minimal steps to reproduce the issue.\n", body)

    def test_asks_for_details_only_on_a_bug(self):
        found = findings(needs_info_confidence="high", missing_info=["repro_steps", "error_or_logs"])
        self.assertEqual(label_issue.build_comment(False, found, []), (None, False))


class TriageTest(unittest.TestCase):
    def run_triage(self, answer_text):
        reply = {"candidates": [{"content": {"parts": [{"text": answer_text}]}}], "usageMetadata": {}}
        candidates = [{"number": 12, "state": "open", "title": "older", "snippet": ""}]
        with (
            tempfile.NamedTemporaryFile("r", suffix=".txt") as output,
            mock.patch.dict(os.environ, {"GEMINI_API_KEY": "key", "GITHUB_OUTPUT": output.name}, clear=True),
            mock.patch.object(label_issue, "github", return_value={"title": "t", "body": "b"}),
            mock.patch.object(label_issue, "fetch_candidates", return_value=candidates),
            mock.patch.object(label_issue, "send", return_value=reply) as send,
            mock.patch.object(label_issue, "report") as report,
            mock.patch("builtins.print"),
        ):
            try:
                label_issue.triage(mock.Mock(issue=50))
            finally:
                self.output = output.read()
        request = label_issue.build_triage_request({"title": "t", "body": "b"}, candidates)
        self.assertEqual(send.call_args.args[3], request)
        return report.call_args.args[0]

    def test_writes_the_checked_findings_to_the_output(self):
        found = findings(duplicate_confidence="high", related_issues=["12"])
        lines = self.run_triage(json.dumps(found))
        self.assertEqual(self.output, f"triage={json.dumps(found)}\n")
        self.assertEqual(
            lines,
            [
                f"Issue #50: `{label_issue.MODEL}` compared it with 1 older issues",
                "- related issues: #12 (confidence: high)",
                "- missing info: none (confidence: none)",
            ],
        )

    def test_exits_without_output_when_the_answer_is_rejected(self):
        with self.assertRaises(SystemExit):
            self.run_triage(json.dumps(findings(duplicate_confidence="high", related_issues=["13"])))
        self.assertEqual(self.output, "")


class CommentTest(unittest.TestCase):
    ASKS_FOR_INFO = json.dumps(findings(needs_info_confidence="high", missing_info=["repro_steps"]))
    GET_ISSUE = ("GET", "issues/50")
    GET_COMMENTS = ("GET", "issues/50/comments?per_page=100")
    GET_PERMISSION = ("GET", "collaborators/reporter/permission")

    def run_comment(self, env, triage, issue, comments=(), permission="read"):
        """Runs the comment command and returns (GitHub calls, reported lines)."""
        calls = []

        def github(method, path, body=None):
            calls.append((method, path) if body is None else (method, path, body))
            if (method, path) == self.GET_ISSUE:
                return issue
            if (method, path) == self.GET_COMMENTS:
                return list(comments)
            if (method, path) == self.GET_PERMISSION:
                return {"permission": permission}
            return {"number": 12}

        with (
            mock.patch.dict(os.environ, env, clear=True),
            mock.patch.object(label_issue, "github", side_effect=github),
            mock.patch.object(label_issue, "report") as report,
        ):
            label_issue.comment(mock.Mock(issue=50, triage=triage))
        return calls, report.call_args.args[0]

    def test_only_previews_unless_post_comments_is_true(self):
        for env in ({}, {"POST_COMMENTS": "false"}, {"POST_COMMENTS": "yes"}, {"DRY_RUN": "false"}):
            with self.subTest(env):
                calls, lines = self.run_comment(env, self.ASKS_FOR_INFO, reported_bug())
                self.assertEqual(calls, [self.GET_ISSUE, self.GET_COMMENTS])
                self.assertEqual(
                    lines[:3],
                    [
                        "- [dry-run] would post the comment and add `status: waiting for response`",
                        "",
                        "<details><summary>Comment preview</summary>",
                    ],
                )
                self.assertIn("- Minimal steps to reproduce the issue.", lines[4])

    def test_posts_the_label_and_then_the_comment(self):
        calls, lines = self.run_comment({"POST_COMMENTS": "true"}, self.ASKS_FOR_INFO, reported_bug())
        body = label_issue.build_comment(True, json.loads(self.ASKS_FOR_INFO), [])[0]
        self.assertEqual(
            calls,
            [
                self.GET_ISSUE,
                self.GET_COMMENTS,
                ("POST", "issues/50/labels", {"labels": ["status: waiting for response"]}),
                ("POST", "issues/50/comments", {"body": body}),
            ],
        )
        self.assertEqual(lines, ["- comment posted, added `status: waiting for response`"])

    def test_confirms_a_related_issue_before_naming_it(self):
        triage = json.dumps(findings(duplicate_confidence="high", related_issues=["12"]))
        calls, lines = self.run_comment({"POST_COMMENTS": "true"}, triage, reported_bug())
        self.assertEqual(calls[:3], [self.GET_ISSUE, ("GET", "issues/12"), self.GET_COMMENTS])
        self.assertEqual(calls[3][:2], ("POST", "issues/50/comments"))
        self.assertIn("may be related to your report: #12.", calls[3][2]["body"])
        self.assertEqual(lines, ["- comment posted"])

    def test_keeps_a_status_label_that_is_already_there(self):
        issue = reported_bug(labels=[{"name": "type: bug"}, {"name": "status: help wanted"}])
        calls, lines = self.run_comment({"POST_COMMENTS": "true"}, self.ASKS_FOR_INFO, issue)
        self.assertEqual([call[:2] for call in calls[2:]], [("POST", "issues/50/comments")])
        self.assertEqual(lines, ["- comment posted"])

    def test_does_not_post_when_the_issue_should_not_get_a_comment(self):
        marked = [{"body": "unrelated"}, {"body": label_issue.COMMENT_MARKER + "\nThanks for opening this issue!"}]
        skipped = [
            (reported_bug(state="closed"), (), "the issue is closed"),
            (reported_bug(user={"type": "Bot"}), (), "the issue was opened by a bot"),
            (reported_bug(author_association="MEMBER"), (), "the issue was opened by a maintainer"),
            (reported_bug(), marked, "the issue already has a triage comment"),
        ]
        for issue, comments, reason in skipped:
            with self.subTest(reason):
                calls, lines = self.run_comment({"POST_COMMENTS": "true"}, self.ASKS_FOR_INFO, issue, comments)
                self.assertTrue(all(call[0] == "GET" for call in calls), calls)
                self.assertEqual(lines[0], f"- comment not posted: {reason}")
                self.assertIn("<details><summary>Comment preview</summary>", lines)

    def test_asks_for_the_permission_of_an_author_who_is_not_shown_as_a_member(self):
        env = {"POST_COMMENTS": "true", "GH_TOKEN": "token"}
        issue = reported_bug(author_association="CONTRIBUTOR")
        calls, lines = self.run_comment(env, self.ASKS_FOR_INFO, issue, permission="write")
        self.assertEqual(calls, [self.GET_ISSUE, self.GET_PERMISSION])
        self.assertEqual(lines[0], "- comment not posted: the issue was opened by a maintainer")
        calls, lines = self.run_comment(env, self.ASKS_FOR_INFO, issue, permission="read")
        self.assertEqual(calls[:3], [self.GET_ISSUE, self.GET_PERMISSION, self.GET_COMMENTS])
        self.assertEqual(lines, ["- comment posted, added `status: waiting for response`"])

    def test_no_comment_when_nothing_was_found(self):
        calls, lines = self.run_comment({"POST_COMMENTS": "true"}, json.dumps(findings()), reported_bug())
        self.assertEqual(calls, [self.GET_ISSUE])
        self.assertEqual(lines, ["- no comment needed"])

    def test_possible_duplicates_are_reported_but_not_posted(self):
        triage = json.dumps(findings(duplicate_confidence="possible", related_issues=["12", "10"]))
        calls, lines = self.run_comment({"POST_COMMENTS": "true"}, triage, reported_bug())
        self.assertEqual(calls, [self.GET_ISSUE])
        self.assertEqual(lines, ["- possibly related, too uncertain for a comment: #12, #10", "- no comment needed"])

    def test_does_not_ask_for_details_when_the_issue_is_not_labelled_a_bug(self):
        issue = reported_bug(labels=[{"name": "type: feature request"}])
        calls, lines = self.run_comment({"POST_COMMENTS": "true"}, self.ASKS_FOR_INFO, issue)
        self.assertEqual(calls, [self.GET_ISSUE])
        self.assertEqual(lines, ["- no comment needed"])

    def test_rejects_findings_that_are_not_valid_before_reading_the_issue(self):
        triage = json.dumps(findings(duplicate_confidence="high", related_issues=["12; echo"]))
        with mock.patch.object(label_issue, "github") as github, self.assertRaises(ValueError):
            label_issue.comment(mock.Mock(issue=50, triage=triage))
        github.assert_not_called()


if __name__ == "__main__":
    unittest.main()

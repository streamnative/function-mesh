#!/usr/bin/env python3
"""Policy checks for this repository's GitHub Actions.

CI here runs pull request checks only. Every workflow must:

* run on pull_request, or on push to master, and nothing else;
* grant the GITHUB_TOKEN only `contents: read`;
* reference no secrets and request no OIDC token;
* pin every action to a full commit SHA;
* not persist checkout credentials or use the Go module cache;
* set concurrency and a job timeout;
* never open a remote shell on the runner.

Run `python .github/scripts/check_workflow_policy.py` to check the workflows,
or add `--self-test` to also check that the rules catch known-bad examples.
"""

import re
import sys
import unittest
from pathlib import Path

import yaml

ROOT = Path(__file__).resolve().parents[2]
WORKFLOWS = ROOT / '.github' / 'workflows'
ACTIONS = ROOT / '.github' / 'actions'

ALLOWED_EVENTS = {'pull_request', 'push'}
PINNED = re.compile(r'[^@\s]+@[0-9a-f]{40}')
# Matched against the raw file text, so comments count too.
FORBIDDEN_TEXT = {
    'secrets': re.compile(r'\bsecrets\b'),
    'pull_request_target': re.compile(r'pull_request_target'),
    'workflow_run': re.compile(r'workflow_run'),
    'id-token': re.compile(r'id-token'),
    'remote shell (tmate/upterm)': re.compile(r'tmate|upterm|ssh-access', re.I),
}


class Loader(yaml.SafeLoader):
    """YAML 1.2 booleans, so the `on` key is not read as True."""


Loader.yaml_implicit_resolvers = {
    key: [(tag, regexp) for tag, regexp in resolvers
          if tag != 'tag:yaml.org,2002:bool']
    for key, resolvers in yaml.SafeLoader.yaml_implicit_resolvers.items()
}
Loader.add_implicit_resolver(
    'tag:yaml.org,2002:bool', re.compile(r'^(?:true|false)$', re.I), list('tTfF'))


def step_violations(steps):
    errors = []
    for step in steps or []:
        action = step.get('uses', '')
        if not action:
            continue
        if not action.startswith('./') and not PINNED.fullmatch(action):
            errors.append(f'action not pinned to a commit SHA: {action}')
        inputs = step.get('with') or {}
        if action.startswith('actions/checkout@') and inputs.get('persist-credentials') is not False:
            errors.append('actions/checkout must set persist-credentials: false')
        if action.startswith('actions/setup-go@') and inputs.get('cache') is not False:
            errors.append('actions/setup-go must set cache: false')
    return errors


def text_violations(text):
    return [f'forbidden text: {name}' for name, pattern in FORBIDDEN_TEXT.items()
            if pattern.search(text)]


def workflow_violations(workflow):
    errors = []
    events = workflow.get('on')
    if isinstance(events, str):
        events = {events: None}
    elif isinstance(events, list):
        events = dict.fromkeys(events)
    events = events or {}
    extra = set(events) - ALLOWED_EVENTS
    if extra:
        errors.append(f'events not allowed: {sorted(extra)}')
    if 'push' in events:
        push = events['push'] or {}
        if push.get('branches') != ['master'] or 'tags' in push:
            errors.append('push may only target the master branch')
    if workflow.get('permissions') != {'contents': 'read'}:
        errors.append('top-level permissions must be exactly {contents: read}')
    if 'concurrency' not in workflow:
        errors.append('concurrency is required')
    for name, job in (workflow.get('jobs') or {}).items():
        permissions = job.get('permissions')
        if permissions is not None and (
                not isinstance(permissions, dict)
                or any(value != 'read' for value in permissions.values())):
            errors.append(f'{name}: job permissions may only be read')
        if 'uses' in job:
            errors.append(f'{name}: reusable workflows are not allowed')
        if 'timeout-minutes' not in job:
            errors.append(f'{name}: timeout-minutes is required')
        errors.extend(f'{name}: {e}' for e in step_violations(job.get('steps')))
    return errors


def check_repository():
    failures = {}
    workflows = sorted(p for p in WORKFLOWS.iterdir() if p.suffix in ('.yml', '.yaml'))
    for path in workflows:
        text = path.read_text()
        errors = text_violations(text) + workflow_violations(yaml.load(text, Loader=Loader))
        if errors:
            failures[path] = errors
    for path in sorted(ACTIONS.glob('**/action.y*ml')) if ACTIONS.exists() else []:
        text = path.read_text()
        action = yaml.load(text, Loader=Loader) or {}
        errors = text_violations(text) + step_violations((action.get('runs') or {}).get('steps'))
        if errors:
            failures[path] = errors
    return workflows, failures


GOOD = {
    'on': {'pull_request': None, 'push': {'branches': ['master']}},
    'permissions': {'contents': 'read'},
    'concurrency': {'group': 'g', 'cancel-in-progress': True},
    'jobs': {'test': {'runs-on': 'ubuntu-latest', 'timeout-minutes': 10, 'steps': [
        {'uses': 'actions/checkout@' + 'a' * 40, 'with': {'persist-credentials': False}},
        {'uses': 'actions/setup-go@' + 'b' * 40, 'with': {'cache': False}},
        {'run': 'make test'},
    ]}},
}


def variant(**changes):
    workflow = yaml.load(yaml.safe_dump(GOOD), Loader=Loader)
    for key, value in changes.items():
        workflow[key] = value
    return workflow


class SelfTest(unittest.TestCase):
    def test_good_workflow_passes(self):
        self.assertEqual(workflow_violations(GOOD), [])

    def test_rejects_other_events(self):
        for event in ('pull_request_target', 'workflow_run', 'schedule', 'release', 'workflow_dispatch'):
            self.assertTrue(workflow_violations(variant(on={event: None})), event)

    def test_rejects_push_outside_master(self):
        self.assertTrue(workflow_violations(variant(on={'push': {'branches': ['**']}})))
        self.assertTrue(workflow_violations(variant(on={'push': {'tags': ['v*']}})))

    def test_rejects_write_permissions(self):
        self.assertTrue(workflow_violations(variant(permissions={'contents': 'write'})))
        self.assertTrue(workflow_violations(variant(permissions='write-all')))
        workflow = variant()
        workflow['jobs']['test']['permissions'] = {'pull-requests': 'write'}
        self.assertTrue(workflow_violations(workflow))

    def test_rejects_unpinned_and_credential_persisting_steps(self):
        for step in ({'uses': 'actions/checkout@v4', 'with': {'persist-credentials': False}},
                     {'uses': 'actions/checkout@' + 'a' * 40},
                     {'uses': 'actions/setup-go@' + 'b' * 40}):
            workflow = variant()
            workflow['jobs']['test']['steps'] = [step]
            self.assertTrue(workflow_violations(workflow), step)

    def test_requires_timeout_and_concurrency(self):
        workflow = variant()
        del workflow['jobs']['test']['timeout-minutes']
        self.assertTrue(workflow_violations(workflow))
        workflow = variant()
        del workflow['concurrency']
        self.assertTrue(workflow_violations(workflow))

    def test_rejects_forbidden_text(self):
        for text in ('token: ${{ secrets.GITHUB_TOKEN }}', 'secrets: inherit',
                     'uses: mxschmitt/action-tmate@x', 'id-token: write'):
            self.assertTrue(text_violations(text), text)


def main():
    if '--self-test' in sys.argv:
        result = unittest.main(argv=[sys.argv[0]], exit=False, verbosity=1).result
        if not result.wasSuccessful():
            return 1
    workflows, failures = check_repository()
    for path, errors in failures.items():
        for error in errors:
            print(f'{path.relative_to(ROOT)}: {error}')
    if failures:
        return 1
    print(f'{len(workflows)} workflows pass the policy checks')
    return 0


if __name__ == '__main__':
    sys.exit(main())

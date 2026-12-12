#!/usr/bin/env python3
"""Prepare a plan, or explicitly collect isolated test-guild localizations.

See command-localization-capture.md. Standard library only; no import-time I/O.
Outgoing specifications are not captures. No runtime registration is changed.
"""

import argparse
import copy
import json
import os
from pathlib import Path
import re
import signal

import capture


# Preserve capture.py's command/option names and invocation shape. These are
# normalized outgoing test texts, not fabricated localized service responses.
JAPANESE = (
    "[hataori test] キャプチャー用コマンド",
    "[hataori test] 必須のテキスト",
    "[hataori test] 任意のテキスト",
)
WRITABLE = {
    "id", "type", "name", "name_localizations", "description",
    "description_localizations", "options", "default_member_permissions",
    "default_permission", "dm_permission", "nsfw", "contexts", "integration_types",
}
METADATA = {"application_id", "guild_id", "version"}


def command_spec():
    commands = copy.deepcopy(capture.TEST_COMMANDS)
    command = commands[0]
    for obj, ja in zip([command] + command["options"], JAPANESE):
        obj["description_localizations"] = {"ja": ja}
    return commands


def command_path(application, guild):
    for value in (application, guild):
        if not re.fullmatch(r"[0-9]{17,20}", value):
            raise ValueError("select explicit application and guild snowflakes")
    return f"/applications/{application}/guilds/{guild}/commands"


def plan(application, guild):
    path = command_path(application, guild)
    return {
        "source": "normalized outgoing collection plan; not service evidence",
        "requests": [
            {"method": "GET", "path": "/applications/@me"},
            {"method": "GET", "path": path + "?with_localizations=true"},
            {"method": "PUT", "path": path, "test_commands": command_spec(),
             "other_commands": "preserve previous writable definitions and IDs"},
            {"method": "GET", "path": path + "?with_localizations=true"},
            {"method": "GET", "path": path + "?with_localizations=true"},
            {"method": "PUT", "path": path, "body": "saved previous definitions and IDs"},
            {"method": "GET", "path": path + "?with_localizations=true"},
        ],
        "observations": {"registration": "unverified", "readback": "unverified",
                         "picker_en": "unverified", "picker_ja": "unverified",
                         "runtime_equality": "unverified"},
    }


def writable(commands):
    """Fail closed rather than drop an unknown previous command field."""
    if not isinstance(commands, list):
        raise ValueError("commands response is not an array")
    result = []
    for command in commands:
        if not isinstance(command, dict) or not {"id", "name", "type"} <= command.keys():
            raise ValueError("incomplete previous command")
        if command.keys() - WRITABLE - METADATA:
            raise ValueError("unknown command fields; cannot promise restoration")
        result.append({key: copy.deepcopy(value) for key, value in command.items()
                       if key in WRITABLE})
    return result


def registration(previous):
    result = copy.deepcopy(previous)
    for test in command_spec():
        for index, old in enumerate(result):
            if (old["type"], old["name"]) == (test["type"], test["name"]):
                # Keep IDs and settings, modifying only the test descriptions.
                updated = copy.deepcopy(old)
                updated.update(copy.deepcopy(test))
                result[index] = updated
                break
        else:
            result.append(test)
    return result


def localization_observations(commands):
    """Report missing/changed returned values without filling any dictionary."""
    if not isinstance(commands, list):
        raise ValueError("commands response is not an array")
    observations = []

    def inspect(expected, returned, path):
        returned = returned if isinstance(returned, dict) else {}
        for key in ("description", "description_localizations"):
            observations.append({
                "path": path + "." + key,
                "observation": ("missing" if key not in returned or returned[key] is None
                                else "matches" if returned[key] == expected[key] else "differs"),
            })
        options = returned.get("options") or []
        for option in expected.get("options", []):
            got = next((o for o in options if o.get("name") == option["name"]), None)
            inspect(option, got, path + "." + option["name"])

    for expected in command_spec():
        got = next((c for c in commands if c.get("type") == expected["type"]
                    and c.get("name") == expected["name"]), None)
        inspect(expected, got, expected["name"])
    return observations


def collect(application, guild, request, record, observe_picker=lambda: {
        "en": "unobserved", "ja": "unobserved"}):
    """Injected request(name, method, path, body) and record(name, object).

    Once a mutation may have started, restoration runs even if transport,
    recording, observation or a handled interrupt fails. Record must durably
    save the snapshot before returning. No token/environment access here.
    """
    path = command_path(application, guild)
    read = path + "?with_localizations=true"
    record("plan", plan(application, guild))
    status, app = request("application", "GET", "/applications/@me", None)
    if status != 200 or not isinstance(app, dict) or app.get("id") != application:
        raise ValueError("token application does not match selected test application")
    status, before = request("commands-before", "GET", read, None)
    if status != 200:
        raise ValueError("cannot snapshot previous commands")
    previous = writable(before)
    record("previous-registration", {"source": "saved previous registration", "commands": before})
    record("restore-request", {"method": "PUT", "path": path, "body": previous})
    wanted = registration(previous)
    outcome = {"restoration": "unverified", "runtime_equality": "unverified",
               "picker": {"en": "unobserved", "ja": "unobserved"}}
    try:
        # Enter the try before calling transport: a lost reply can still mean
        # the server applied the request. Even a rejected PUT gets restoration.
        status, returned = request("commands-set", "PUT", path, wanted)
        if status != 200:
            raise RuntimeError("registration failed; inspect raw evidence")
        record("registration-observations", {"observations": localization_observations(returned)})
        for name in ("commands-after", "commands-repeat"):
            status, returned = request(name, "GET", read, None)
            if status != 200:
                raise RuntimeError("readback failed; inspect raw evidence")
            record(name + "-observations", {"observations": localization_observations(returned)})
        outcome["picker"] = observe_picker()
    finally:
        # Do not make recording a prerequisite to this restoration attempt.
        try:
            status, _ = request("commands-restore", "PUT", path, previous)
            if status != 200:
                raise RuntimeError("restoration PUT failed; manual recovery required")
            status, restored = request("commands-restored", "GET", read, None)
            if status != 200 or writable(restored) != previous:
                raise RuntimeError("restoration readback differs; manual recovery required")
            outcome["restoration"] = "matches saved writable definitions and IDs"
        finally:
            record("outcome", outcome)
    return outcome


def sync_directory(path):
    directory = os.open(path, os.O_RDONLY)
    try:
        os.fsync(directory)
    finally:
        os.close(directory)


class Evidence(capture.Raw):
    def __init__(self, path):
        # Refuse existing directories, files and symlinks, including dangling ones.
        Path(path).mkdir(mode=0o700)
        # Persist the new directory entry itself before any network operation.
        sync_directory(Path(path).parent)
        super().__init__(str(path))

    def save(self, name, obj):
        # Raw's default save overwrites. Evidence must be new and durable,
        # especially the recovery snapshot written before any registration PUT.
        with self.lock, open(Path(self.path) / (name + ".json"), "x") as stream:
            json.dump(obj, stream, indent=1, ensure_ascii=False)
            stream.write("\n")
            stream.flush()
            os.fsync(stream.fileno())
        sync_directory(self.path)


def picker_notes():
    return {language: input(f"Picker {language}: record descriptions/client version or unobserved: ")
            for language in ("en", "ja")}


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=("plan", "collect"))
    parser.add_argument("--application", required=True)
    parser.add_argument("--guild", required=True)
    parser.add_argument("--output")
    parser.add_argument("--isolated-test-app-and-guild", action="store_true")
    args = parser.parse_args(argv)
    outgoing = plan(args.application, args.guild)
    if args.mode == "plan":
        print(json.dumps(outgoing, indent=2, ensure_ascii=False))
        return
    if not args.isolated_test_app_and_guild or not args.output:
        parser.error("collection requires an isolated test app/guild and new --output")
    raw = Evidence(args.output)

    def interrupted(signum, frame):
        raise KeyboardInterrupt

    previous_handler = signal.signal(signal.SIGTERM, interrupted)
    try:
        collect(args.application, args.guild,
                lambda name, method, path, body: capture.rest(raw, name, method, path, body),
                raw.save, picker_notes)
    finally:
        signal.signal(signal.SIGTERM, previous_handler)


if __name__ == "__main__":
    main()

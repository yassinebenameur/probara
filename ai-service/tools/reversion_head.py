"""Carry an approved head, unchanged, into a new artifact version for a new CPU format.

An approved artifact is immutable, and its manifest cpu_format records the
torch its held-out evidence was produced with, so a dependency upgrade that
changes probara_ai.cpu.CPU_FORMAT turns it into a historical record
(probara_ai.contract.historical_reason). No retraining is needed to ship the
same head again; it needs a new version that is validated again.

This writes <output> (= artifacts/<version>) with the source's
head.safetensors byte for byte and its training record (training-config.json,
evaluation.json, provenance.json, upstream.json and the notices) unchanged,
rl_agent_config.json with model_name set to the new version, and a manifest
naming the source (`reversioned_from`), then records the composition with
the pinned base, which must reproduce the source's composed weights exactly.
It never copies calibration.json or cpu-evaluation.json and never approves:
run training/validate_cpu.py on the result, which calibrates on the
calibration partition and scores the held-out partition under the current CPU
format like any candidate. Any failure removes the partial output.

    PYTHONPATH=ai-service:ai-service/training python ai-service/tools/reversion_head.py \\
      --source ai-service/artifacts/<source version> --version <new version> --base BASE_DIR \\
      --output ai-service/artifacts/<new version> --work ai-service/.cache/composed
"""
import argparse
import json
import os
from pathlib import Path
import shutil
import sys

ROOT = Path(__file__).resolve().parents[1]
for _path in (ROOT, ROOT / "training"):
    if str(_path) not in sys.path:
        sys.path.insert(0, str(_path))
os.environ.update(HF_HUB_OFFLINE="1", TRANSFORMERS_OFFLINE="1", USE_TF="0", CUDA_VISIBLE_DEVICES="")

from compose_artifact import (CONFIG, HEAD, check_version, load_manifest, prepare_output,  # noqa: E402
                              record_composed, save_json, verify_committed, write_manifest)
from upstream import LOCK, verify_base  # noqa: E402

# Training record copied unchanged; calibration and the CPU report are the
# new version's own, written by validate_cpu.py.
CARRIED = (HEAD, "LICENSE", "THIRD-PARTY-NOTICES", "base-model-card.md", "upstream.json", "provenance.json",
           "evaluation.json", "training-config.json")


def reversion(source, version, base, output, work, lock=LOCK):
    from probara_ai.contract import VERSION, artifact_state_format
    from probara_ai.cpu import CPU_FORMAT
    source, base, output, work = Path(source), Path(base), Path(output), Path(work)
    manifest = load_manifest(source)
    verify_committed(source, manifest, lock)
    check_version(version)
    if manifest.get("release_approved") is not True:
        raise ValueError(f"{manifest['version']} is not release-approved; a head that failed the gate gets no second "
                         "attempt under a new CPU format")
    if version == manifest["version"]:
        raise ValueError("The new version must differ from the source's")
    if manifest.get("catalogue") != VERSION:
        raise ValueError(f"{manifest['version']} answers catalogue {manifest.get('catalogue')}, not {VERSION}; "
                         "its head cannot serve the current options")
    if manifest.get("cpu_format") == CPU_FORMAT:
        raise ValueError(f"{manifest['version']} already records the current CPU format; nothing to re-version")
    if not manifest.get("composed"):
        raise ValueError("Source has no recorded composition")
    missing = [name for name in CARRIED if name not in manifest["files"]]
    if missing:
        raise ValueError("Source lacks " + ", ".join(missing))
    composed = work / version
    if composed.exists():
        raise ValueError(f"Compose directory {composed} already exists; remove it first")
    verify_base(base, lock)
    prepare_output(output, version)
    try:
        for name in CARRIED:
            shutil.copyfile(source / name, output / name)
            (output / name).chmod(0o644)
        config = json.loads((source / CONFIG).read_text())
        save_json(output / CONFIG, {**config, "model_name": version})
        (output / CONFIG).chmod(0o644)
        written = write_manifest(output, version, artifact_state_format(manifest), release_approved=False,
                                 cpu_format=CPU_FORMAT, lock=lock,
                                 extra={"reversioned_from": {"version": manifest["version"],
                                                             "cpu_format": manifest.get("cpu_format")}})
        if written["head_sha256"] != manifest["head_sha256"]:
            raise ValueError("Copied head differs from the source's")
        record_composed(output, base, composed, expect_model_sha256=manifest["composed"]["model.safetensors"],
                        lock=lock)
        result = load_manifest(output)
        verify_committed(output, result, lock)
        return result
    except BaseException:
        shutil.rmtree(output, ignore_errors=True)
        shutil.rmtree(composed, ignore_errors=True)
        raise


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--source", type=Path, required=True, help="approved artifact whose head is carried over")
    parser.add_argument("--version", required=True, help="new version; also the output directory name")
    parser.add_argument("--base", type=Path, required=True, help="verified pinned base checkpoint directory")
    parser.add_argument("--output", type=Path, required=True, help="new, empty ai-service/artifacts/<version>")
    parser.add_argument("--work", type=Path, required=True, help="compose root, e.g. ai-service/.cache/composed")
    args = parser.parse_args()
    result = reversion(args.source, args.version, args.base, args.output, args.work)
    print(json.dumps({key: result[key] for key in ("version", "head_sha256", "cpu_format", "reversioned_from")},
                     indent=2))

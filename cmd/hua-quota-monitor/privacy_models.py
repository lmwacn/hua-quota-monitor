"""Tide 本地隐私模型的安装和推理入口。"""
import hashlib
import json
import os
import platform
import shutil
import struct
import subprocess
import sys
import tempfile
import urllib.request
import zipfile
from pathlib import Path

GUARD_URL = "https://huggingface.co/QuantumNous/astrlink-guard/resolve/7216b6a3b897ef903d4b1ba367ae6fb95b0fa5e4/int8/"
GUARD_FILES = {
    "model_int8.onnx": "0a070d3113615e33ba3b84d6bd486f663a377c04c4b056e7381732179f51832a",
    "model_int8.onnx_data": "0ba34216ceead01e0ae2dfd8e46d52b67e7aee80b04f722d9b758613a91c0067",
    "tokenizer.json": "0cf3b235ef125658015a6c8026a5fe6f28088bf825101a990ec18a10200feef4",
}
PF_SHA = "80efc1803eda7c095a79741d2008c07e2e0a57b01bac8825fbeb448fd097998c"
PF_FILE = "privacy-filter-q8-80efc1803eda.gguf"
PF_URL = "https://huggingface.co/LocalAI-io/privacy-filter-GGUF/resolve/935d86882f4b5dc6e0eef05aae48ae5ba0a82a7a/privacy-filter-q8.gguf"
PF_ZIP = {"arm64": "ad4cd32db6cced9997534648fbfe2b0ec51f3f5133f727441d343a56021c5357",
          "amd64": "4b1575c2e1bf8e1686f9ac74a38f65efb70f3dddf234db163bddbd083fe23e58"}


def digest(path):
    h = hashlib.sha256()
    with path.open("rb") as f:
        for chunk in iter(lambda: f.read(1024 * 1024), b""):
            h.update(chunk)
    return h.hexdigest()


def fetch(path, url, checksum, cached=None):
    if path.is_file() and digest(path) == checksum:
        return
    with tempfile.TemporaryDirectory(dir=path.parent) as temp:
        staged = Path(temp) / "asset"
        if cached and cached.is_file():
            shutil.copy2(cached, staged)
        if not staged.exists() or digest(staged) != checksum:
            with urllib.request.urlopen(url, timeout=90) as src, staged.open("wb") as dst:
                shutil.copyfileobj(src, dst)
            if digest(staged) != checksum:
                raise ValueError("模型文件校验失败")
        staged.replace(path)


def install(root, model):
    root.mkdir(mode=0o700, parents=True, exist_ok=True)
    if model == "astrlink":
        uv = shutil.which("uv") or str(Path.home() / ".local/bin/uv")
        env = root / "env"
        if not (env / "bin/python").exists():
            subprocess.run([uv, "venv", "--python", "3.13", str(env)], check=True)
        if not (env / ".tide-runtime-v1").exists():
            subprocess.run([uv, "pip", "install", "--python", str(env / "bin/python"),
                        "onnxruntime==1.23.2", "tokenizers==0.22.1", "numpy==2.2.6"], check=True)
            (env / ".tide-runtime-v1").touch()
        for name, sha in GUARD_FILES.items():
            fetch(root / name, GUARD_URL + name, sha)
    elif model == "privacy-filter":
        arch = {"arm64": "arm64", "x86_64": "amd64"}[platform.machine()]
        name = "pf-serve-darwin-" + arch + ".zip"
        archive = root / name
        fetch(archive, "https://github.com/yetone/magpie/releases/download/pf-v5/" + name, PF_ZIP[arch])
        with zipfile.ZipFile(archive) as z, tempfile.TemporaryDirectory(dir=root) as temp:
            for member in z.namelist():
                base = Path(member).name
                if base == "pf-serve" or base.startswith("LICENSE"):
                    out = Path(temp) / base
                    out.write_bytes(z.read(member))
                    out.chmod(0o700)
                    out.replace(root / base)
        fetch(root / PF_FILE, PF_URL, PF_SHA, Path.home() / ".cache/magpie/privacy-filter" / PF_FILE)
    else:
        raise ValueError("未知模型")


def guard_detector(root):
    import numpy as np
    import onnxruntime as ort
    from tokenizers import Tokenizer
    tok = Tokenizer.from_file(str(root / "tokenizer.json"))
    tok.no_padding()
    tok.enable_truncation(max_length=512, stride=48)
    opts = ort.SessionOptions()
    opts.intra_op_num_threads = 2
    net = ort.InferenceSession(str(root / "model_int8.onnx"), sess_options=opts,
                               providers=["CPUExecutionProvider"])

    def detect(text):
        enc = tok.encode(text)
        spans = []
        for win in [enc, *enc.overflowing]:
            fields = {"input_ids": win.ids, "attention_mask": win.attention_mask, "token_type_ids": win.type_ids}
            feed = {i.name: np.array([fields[i.name]], dtype=np.int64) for i in net.get_inputs()}
            logits = net.run(None, feed)[0][0]
            probs = np.exp(logits - logits.max(axis=-1, keepdims=True))
            probs /= probs.sum(axis=-1, keepdims=True)
            start = end = tag = None
            for (a, b), scores in zip(win.offsets, probs):
                label = int(scores.argmax())
                kind = (label + 1) // 2
                valid = label and a < b and scores[label] >= 0.8
                if start is not None and (not valid or label % 2 or kind != tag):
                    spans.append((start, end))
                    start = None
                if valid:
                    start, end, tag = a if start is None else start, b, kind
            if start is not None:
                spans.append((start, end))
        return spans
    return detect


def pf_detector(root):
    proc = subprocess.Popen([str(root / "pf-serve"), str(root / PF_FILE)], stdin=subprocess.PIPE,
                            stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
    def read(n):
        data = proc.stdout.read(n)
        if len(data) != n:
            raise ValueError("推理进程提前退出")
        return data
    if "device" not in json.loads(proc.stdout.readline()):
        raise ValueError("模型加载失败")

    def detect(text):
        spans = []
        for offset in range(0, len(text), 464):
            piece = text[offset:offset + 512].encode()
            proc.stdin.write(struct.pack("<II", 1, len(piece)) + piece)
            proc.stdin.flush()
            if struct.unpack("<I", read(4))[0]:
                raise ValueError("推理失败")
            count, = struct.unpack("<I", read(4))
            if count > len(piece):
                raise ValueError("模型结果无效")
            for _ in range(count):
                a, b, score, size = struct.unpack("<IIfB", read(13))
                read(size)
                if not 0 <= a < b <= len(piece) or not 0 <= score <= 1:
                    raise ValueError("模型位置无效")
                if score >= 0.5:
                    spans.append((offset + len(piece[:a].decode()), offset + len(piece[:b].decode())))
        return spans
    return detect


def redact(text, detect):
    spans = sorted(detect(text))
    out, cursor = [], 0
    for a, b in spans:
        if b <= cursor:
            continue
        if a >= cursor:
            out.extend((text[cursor:a], "[REDACTED]"))
        cursor = b
    return "".join(out) + text[cursor:]


if __name__ == "__main__":
    operation, model, folder = sys.argv[1:]
    root = Path(folder)
    if operation == "install":
        install(root, model)
    elif operation == "scan":
        detector = guard_detector(root) if model == "astrlink" else pf_detector(root)
        for line in sys.stdin:
            print(json.dumps(redact(json.loads(line), detector), ensure_ascii=False), flush=True)

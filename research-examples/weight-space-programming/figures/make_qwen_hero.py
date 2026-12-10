"""Hero image for the competition-math case: where post-training changed one Qwen3-1.7B matrix.

D = W_inst - W_base for one weight matrix. Every entry is drawn faint; the entries in the top 10% of |D|,
the ones the sparse extrapolation edit pushes further, are drawn in the accent colour.

W_base comes from the local Hugging Face cache (Qwen/Qwen3-1.7B-Base). For W_inst only the one tensor is
fetched from Qwen/Qwen3-1.7B with HTTP range requests, so the 3.4 GB checkpoint is not downloaded.

Run: uv run --no-project --with numpy --with pillow python3 make_qwen_hero.py
"""

import glob
import json
import os
import struct
import urllib.request

import numpy as np
from PIL import Image

TENSOR = "model.layers.20.self_attn.o_proj.weight"
INST_REPO = "https://huggingface.co/Qwen/Qwen3-1.7B/resolve/main/"
OUT = os.path.join(os.path.dirname(os.path.abspath(__file__)), "qwen-hero.png")


def bf16(raw: bytes, shape: list[int]) -> np.ndarray:
    bits = np.frombuffer(raw, dtype=np.uint16).astype(np.uint32) << 16
    return bits.view(np.float32).reshape(shape)


def read_local(path: str, name: str) -> np.ndarray:
    with open(path, "rb") as f:
        size = struct.unpack("<Q", f.read(8))[0]
        meta = json.loads(f.read(size))[name]
        start, end = meta["data_offsets"]
        f.seek(8 + size + start)
        return bf16(f.read(end - start), meta["shape"])


def fetch_range(url: str, start: int, end: int) -> bytes:
    req = urllib.request.Request(url, headers={"Range": f"bytes={start}-{end - 1}"})
    with urllib.request.urlopen(req) as resp:
        return resp.read()


def read_remote(repo: str, name: str) -> np.ndarray:
    # The instruct checkpoint is sharded; the index says which shard holds the tensor.
    with urllib.request.urlopen(repo + "model.safetensors.index.json") as resp:
        url = repo + json.load(resp)["weight_map"][name]
    size = struct.unpack("<Q", fetch_range(url, 0, 8))[0]
    meta = json.loads(fetch_range(url, 8, 8 + size))[name]
    start, end = meta["data_offsets"]
    return bf16(fetch_range(url, 8 + size + start, 8 + size + end), meta["shape"])


def main() -> None:
    base_file = glob.glob(os.path.expanduser(
        "~/.cache/huggingface/hub/models--Qwen--Qwen3-1.7B-Base/snapshots/*/model.safetensors"))[0]
    d = read_remote(INST_REPO, TENSOR) - read_local(base_file, TENSOR)
    mag = np.abs(d)
    top = mag >= np.quantile(mag, 0.9)

    # Pool 4x4 blocks so the image keeps the matrix's structure at a size a page can carry.
    k = 4
    h, w = (s // k * k for s in mag.shape)
    share = top[:h, :w].reshape(h // k, k, w // k, k).mean(axis=(1, 3))
    # Stretch so heads that changed most stand out and the rest recede into the card.
    alpha = np.clip((share - 0.04) / 0.26, 0, 1) ** 1.4

    rgba = np.zeros((*share.shape, 4), dtype=np.uint8)
    rgba[..., :3] = (168, 45, 92)  # #a82d5c
    rgba[..., 3] = (alpha * 235).astype(np.uint8)
    img = Image.fromarray(rgba, "RGBA").resize((share.shape[1] * 3, share.shape[0] * 3), Image.NEAREST)
    img.save(OUT)
    print(TENSOR, d.shape, "top-10% threshold", float(np.quantile(mag, 0.9)), "->", OUT, img.size)


if __name__ == "__main__":
    main()

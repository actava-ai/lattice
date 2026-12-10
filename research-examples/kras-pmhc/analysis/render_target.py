"""Render the archived HLA/peptide target as a transparent orthographic illustration."""
import argparse
from pathlib import Path

import numpy as np
from PIL import Image
from scipy.ndimage import gaussian_filter


def project(pdb):
    atoms = [line for line in pdb.read_text().splitlines()
             if line.startswith("ATOM") and line[16] in " A" and line[76:78].strip() != "H"]
    coords = np.array([[float(line[k:k + 8]) for k in (30, 38, 46)] for line in atoms])
    chain = np.array([line[21] for line in atoms])
    alpha = np.array([line[12:16].strip() == "CA" for line in atoms])
    peptide = coords[(chain == "C") & alpha]
    center = peptide.mean(axis=0)
    horizontal = peptide[-1] - peptide[0]
    horizontal /= np.linalg.norm(horizontal)
    view = center - coords[chain == "A"].mean(axis=0)
    view -= horizontal * np.dot(view, horizontal)
    view /= np.linalg.norm(view)
    xyz = (coords - center) @ np.stack([horizontal, np.cross(view, horizontal), view]).T
    angle = .28
    xyz[:, :2] = xyz[:, :2] @ np.array([[np.cos(angle), np.sin(angle)],
                                         [-np.sin(angle), np.cos(angle)]])
    return xyz, chain == "C"


def render(pdb, output):
    xyz, peptide = project(pdb)
    scale = 15
    radius = 2.28 * scale
    xy = xyz[:, :2] * [scale, -scale]
    xy -= xy.min(axis=0) - radius - 2
    width, height = np.ceil(xy.max(axis=0) + radius + 2).astype(int)
    depth = np.full((height, width), -np.inf)
    highlight = np.zeros_like(depth, dtype=bool)
    for (x, y), z, is_peptide in zip(xy, xyz[:, 2], peptide):
        left, top = int(x - radius), int(y - radius)
        right, bottom = int(x + radius + 1), int(y + radius + 1)
        yy, xx = np.ogrid[top:bottom, left:right]
        distance = radius**2 - (xx - x)**2 - (yy - y)**2
        front = z + np.sqrt(np.maximum(0, distance)) / scale
        patch = depth[top:bottom, left:right]
        update = (distance >= 0) & (front > patch)
        patch[update] = front[update]
        highlight[top:bottom, left:right][update] = is_peptide

    visible = np.isfinite(depth)
    smooth = gaussian_filter(np.where(visible, depth, -20), 2)
    gy, gx = np.gradient(smooth * scale)
    light = np.clip((.35 * gx + .48 * gy + 1) / np.sqrt(1 + gx**2 + gy**2) / 1.17, 0, 1)
    shadow = np.clip((gaussian_filter(smooth, 18) - smooth) / 3, 0, .7)
    brightness = .81 + .19 * light - .24 * shadow
    color = np.where(highlight[:, :, None], [208, 85, 59], [216, 220, 222])
    rgb = np.uint8(color * brightness[:, :, None])
    Image.fromarray(np.dstack([rgb, visible.astype("uint8") * 255])).save(output)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("pdb", type=Path, help="g12d_closed.pdb from the campaign target archive")
    args = parser.parse_args()
    render(args.pdb, Path(__file__).resolve().parents[1] / "paper" / "target-surface.png")

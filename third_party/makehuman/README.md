# MakeHuman assets

A subset of the MakeHuman 1.x asset data, copied from
https://github.com/makehumancommunity/makehuman at commit
a8bc2d54ff0ac92e78ff71431b1023eda42bf482 (2024-06-26), path `makehuman/data/`.

These assets are released under CC0 (see `LICENSE.ASSETS.md`). MakeHuman's
program code is AGPL and none of it is included or translated here; the
blending rules in `lib/makehuman` are written from the asset naming.

Included, with MakeHuman's layout so paths match:

- `data/3dobjs/base.obj`: the hm08 base mesh (skin, helper geometry, joint cubes).
- `data/targets/**/*.target`: every morph target (thumbnail images omitted).
- `data/modifiers/*.json`: modifier definitions and slider layout.
- `data/rigs/default.mhskel`, `default_weights.mhw`: default skeleton and skin weights.
- `data/eyes/{high-poly,low-poly}/`: eye meshes (`.obj`) and their fitting
  to the base mesh's eye helper geometry (`.mhclo`); `data/eyes/materials/`:
  the brown eye material and texture (thumbnails omitted).

The `.target`, `.obj`, `.mhw` and `.png` files are stored with Git LFS (see the
repository's `.gitattributes`).

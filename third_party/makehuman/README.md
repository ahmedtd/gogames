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

## Community proxy meshes

`data/proxymeshes/` holds user-contributed skin replacements from the
MakeHuman community site, which shut down in October 2026. They were
retrieved from the Internet Archive; each is CC0 both on its asset page
and in its file headers.

- `female_generic_with_simplified_genitals_fixed/`: "Female generic with
  simplified genitals (fixed)", a full-body topology with simplified
  female genitalia (13,914 quads), fitted to the hm08 body.
  - OBJ by wolgade, derived from MakeHuman's official CC0 female generic
    topology; `.proxy` fitting by spamrakuen (a fix to the lips).
  - License: CC0 (asset page and both file headers).
  - Asset page: http://web.archive.org/web/20261019191723/http://www.makehumancommunity.org/proxy/female_generic_with_simplified_genitals_fixed.html
  - Files: http://web.archive.org/web/20260830160136id_/http://www.makehumancommunity.org/sites/default/files/proxies/6454/1683292766/female_generic_with_simplified_genitals_fixed.proxy
    and http://web.archive.org/web/20260830160152id_/http://www.makehumancommunity.org/sites/default/files/proxies/6454/1683293144/female_generic_with_simplified_genitals_fixed.obj
  - SHA-256: `300a50b7…` (.proxy), `faa9be93…` (.obj).

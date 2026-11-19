# Native document figures

The SVG label and CSS conversion in `diagram.go` is adapted from
[sorrycc/Mayoi](https://github.com/sorrycc/Mayoi/blob/a9c4e79f9118f52ea8fd2c9ed65d17fba008ba81/cmd/mayoi/mermaid.go).
The upstream MIT license is in `LICENSE.mayoi`.

The two gzip files are byte-for-byte from `cmd/mayoi/` at the same commit. Their
embedded banners contain the upstream notices. Upstream's
[`scripts/mathjax.sh`](https://github.com/sorrycc/Mayoi/blob/a9c4e79f9118f52ea8fd2c9ed65d17fba008ba81/scripts/mathjax.sh)
and [`scripts/pele.sh`](https://github.com/sorrycc/Mayoi/blob/a9c4e79f9118f52ea8fd2c9ed65d17fba008ba81/scripts/pele.sh)
record the build inputs. The bundled versions are MathJax 3.2.2 and Pele 1.9.0.

| Asset | SHA-256 |
| --- | --- |
| mathjax.js.gz | ff22460054f35275ee4fdb4cdf63050ecce61580201c365421bdca67e503f20f |
| pele.js.gz | 87ddb3517cf671259d10bf2e61d377e93ff89d334cb8ba6c2d06906596d2206d |

The scripts are evaluated through Goja and return drawing data. No WebView,
system JavaScript runtime or fork of the SDK is required.

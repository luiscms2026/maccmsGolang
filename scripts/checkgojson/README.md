# checkgojson

验证 `go test -json` 输出是否真正运行并跑过了清单中列出的每个用例。这是 `AGENTS.md` 要求的“防空跑”门槛：`go test -run ...` 在没有任何用例匹配时仍会退出 0，因此必须比对 `run/pass/skip/fail` 事件与应验清单的集合差。

## 用法

```sh
cd scripts/checkgojson
mise exec -- go run . -manifest <清单文件> -input <go-test-json输出>
# 或从 stdin 读 go test -json 输出
go test -json -count=1 ./... | mise exec -- go run . -manifest <清单文件>
```

`-input` 缺省为 `-`（stdin）。

## 清单格式

每行 `<包路径> <测试全名>`，测试名可含 `/` 子测试路径；`#` 开头和空行忽略。同一 `(包路径, 测试名)` 不得重复，重复会以 exit 2 拒绝（防止“expected”计数被抬高或漏写其它用例）：

```
# 示例
github.com/flipped-aurora/gin-vue-admin/server/domain/01-admin TestD01
github.com/flipped-aurora/gin-vue-admin/server/domain/01-admin TestD01/G01
```

## 退出码与判据

- `0`：清单中每个用例都有 `run` 且有 `pass` 事件（无 `skip`/`fail`）。
- `1`：任一以下问题：用例缺失（无 `run`）、`skip`、`fail`、仅跑父测试（子测试未跑）、零测试、`run` 后无终态、所在包缺失/跳过/失败，以及清单之外的包/测试失败（如其它包编译失败或非清单内测试失败，输出 `UNEXPECTED-FAIL` / `UNEXPECTED-PKG-FAIL`）。
- `2`：清单缺失、清单为空、清单或输入文件无法读取、清单含重复条目。

## 自测

```sh
cd scripts/checkgojson
mise exec -- go test ./...
```

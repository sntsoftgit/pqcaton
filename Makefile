# SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
# SPDX-License-Identifier: BUSL-1.1
.PHONY: all e2e-demo test-pg check-licenses check-text check-prose prose-baseline check-lang check-docs check-cases check-fmt check-modzip check-releasecheck build test generate verify-generated check-reuse release-check release-check-fast release-verify

all: check-licenses check-text check-prose check-lang check-docs check-cases check-fmt check-modzip check-releasecheck build test

# 라이선스 관문: 듀얼 라이선스를 실제로 지키는 장치.
# 카피레프트가 하나라도 링크되면 상업 라이선스로 낼 수 없다(→ CONTRIBUTING.md).
check-licenses:
	@go run ./tools/checklicenses
	@# REUSE 가 읽는 라이선스 원문은 LICENSE 와 바이트까지 같아야 한다. LICENSE 만 고치면 둘이 어긋난다.
	@cmp -s LICENSE LICENSES/BUSL-1.1.txt || { echo "✗ LICENSES/BUSL-1.1.txt 가 LICENSE 와 다르다. cp LICENSE LICENSES/BUSL-1.1.txt"; exit 1; }

# 코드와 그 출력은 영어, 화면만 두 말이다(CONTRIBUTING.md). 문자열 하나를 옮기지
# 않으면 그 자리만 한국어로 뜨는데 눈으로는 못 찾는다. 그래서 파서로 본다.
check-text:
	@go run ./tools/checktext

# 문체 관문: 문서와 화면 문구의 한국어. **한 번 걷어낸 말이 다시 들어오지 않게** 막는다.
#
# 눈으로 지킨 규칙은 남지 않는다. 폼에 넣는 문서는 check-form-text.py가 막고 있어 엠대시가
# 하나도 없는데, 그 관문이 보지 않는 문서에는 천 개가 넘게 쌓여 있었다.
#
# **지금 있는 것은 기준선에 적어 두고 늘어나는 것만 막는다**(tools/checkprose/baseline.tsv).
# 고쳐서 줄었으면 `$(MAKE) prose-baseline`으로 기준선을 내리고 함께 커밋한다.
# 그러지 않으면 관문이 「낡았다」고 막는다. 걷어낸 자리가 도로 채워지는 것을 그렇게 잡는다.
#
# **엔진은 상류(pqcota)에 있고, 이 리포에는 설정만 있다**(tools/checkprose/의 rules·notices·
# overlap·files·baseline). 판을 고정해 돌리고 최신을 받지 않는다. 올릴 때는 여기 판을 바꾸고
# 관문을 다시 돌려 기준선이 그대로인지 본다. 계약 의존은 go.mod가 정하고 이 판과 무관하다.
PROSE_CHECKER := github.com/randyinthedev-hash/pqcota/tools/checkprose@v0.9.1
check-prose:
	@go run $(PROSE_CHECKER) -dir tools/checkprose

prose-baseline:
	@go run $(PROSE_CHECKER) -dir tools/checkprose -baseline

# 두 말 관문: 공개 사이트 두 장의 한국어와 영어가 짝을 이루는지 잰다.
#
# 그 두 장은 문구를 두 벌 적어 두고 CSS로 한쪽을 숨긴다. **한쪽 말로 볼 때는 멀쩡해 보이는
# 고장이 생긴다.** `<span lang="ko">`를 닫지 않은 자리가 아홉 곳 있었는데, 파서가 뒤따르는
# 영어를 그 안으로 넣어서 영어로 열면 표 머리글 여섯과 표 셀 셋이 통째로 빈칸이 됐다.
# 한국어로는 아홉 자리가 다 멀쩡했다.
#
# **위의 관문 넷이 그것을 하나도 잡지 못했다.** 사람이 사이트를 영어로 열어 본 날에야 드러났다.
# 글자를 세는 검사로는 안 된다 — 닫는 태그가 빠져도 글자는 그대로 남는다. 고장이 브라우저가
# 그 HTML을 **어떻게 읽는가**에서 생기므로 같은 규칙으로 읽는 파서라야 보인다.
check-lang:
	@go run ./tools/checklang

# 케이스 관문: docs/testcases.md의 번호와 실제 테스트를 맞댄다.
#
# 문서가 「케이스 번호가 곧 테스트 파일 링크입니다」라고 약속해 놓고 백일흔넷 가운데 링크가
# 하나도 없었다. 약속을 사람이 지키게 두면 이렇게 된다.
#
# 링크는 손으로 붙이지 않는다. `go run ./tools/checkcases -write`가 찍는다. 손으로 붙이면
# 파일을 옮기는 날 링크 전부가 한꺼번에 썩는다.
#
# **어느 문서가 어느 접두어를 맡는지는 tools/checkcases/docs.tsv에 있다.** 엔진은 리포마다
# 같고 다른 것은 그 표뿐이다.
# 문서 관문: 영어 기본 문서(x.md)와 한국어 짝(x.ko.md), 그 첫 줄의 언어 전환 줄, 리포 안 상대 링크와 앵커, 두 판의 판 번호 ·
# 케이스 ID · 셸 명령이 같은지 잰다(tools/checkdocs). 짝이 없어도 되는 문서는 tools/checkdocs/single.txt에 까닭과 함께 적는다.
check-docs:
	@go run ./tools/checkdocs

check-cases:
	@go run ./tools/checkcases

# 서식 관문: `gofmt`가 고칠 것이 남아 있으면 멈춘다.
#
# **문구만 고치는 날에 아무 표시 없이 어긋난다.** var 블록의 정렬은 이름 하나가 길어지면 옆 줄까지
# 함께 움직이는데, 빌드도 테스트도 그것을 보지 않는다. 며칠 쌓이면 그 다음 diff에서 진짜
# 바뀐 줄이 정렬 줄에 묻힌다.
check-fmt:
	@out=$$(gofmt -l .); \
	if [ -n "$$out" ]; then \
		echo "✗ gofmt 가 고칠 것이 남았다. gofmt -w . 로 맞출 것:"; echo "$$out"; exit 1; \
	fi; \
	echo "✓ gofmt check passed"

# 모듈 관문: 이 리포를 Go 모듈로 받을 수 있는지 잰다(go 명령이 모듈 zip 을 만들 때 쓰는 검사).
#
# **빌드 · 시험 · 종단 검증은 모두 체크아웃에서 돌아 이것을 보지 않는다.** v0.26.2는 시험 픽스처
# 디렉토리 이름(`testdata/nul`)이 Windows 예약어라 모듈 zip 이 만들어지지 않았고, 안내서의
# `go install ...@v0.26.2` 가 실패했다. 발행한 뒤 프록시에서 처음 드러났다.
#
# 도구는 x/mod 를 쓰는 별도 모듈이라(본 모듈의 의존성을 늘리지 않는다) 그 디렉토리에서 돌린다.
#
# 도구의 시험 출력은 통과할 때만 숨긴다. 실패한 출력까지 버리면 make 가 종료코드 2만 남기고 무엇이 틀렸는지 알 수 없다.
check-modzip:
	@cd tools/checkmodzip && { out=$$(go test -count=1 . 2>&1) || { echo "$$out"; echo "✗ checkmodzip tool tests failed"; exit 1; }; } && go run . ../..

# 발행 관문 도구의 시험. 도구가 별도 모듈이라 `go test ./...`가 보지 않으므로 여기서 돌린다. 출력은 위와 같이 다룬다.
check-releasecheck:
	@cd tools/releasecheck && { out=$$(go test -count=1 ./... 2>&1) || { echo "$$out"; echo "✗ releasecheck tool tests failed"; exit 1; }; } && echo "✓ releasecheck tool tests passed"

build:
	go build ./...

test:
	go test ./... -count=1

# Postgres 계약 시험(IC-S26 · IC-D5 등). PQCOTA_TEST_DSN 을 읽는 시험이 든 패키지를 모두 돌린다. 일반 `make test` 는 DSN 이
# 없으면 그 시험을 건너뛰지만, 이 대상은 **건너뛰지 않는다**: DSN 이 없으면 실패하고, 시험 하나라도 건너뛰면 실패하며, IC-S26
# 이 통과하지 않았으면 실패한다. 출력에 DSN 원문이 나오면 실패한다(DSN 은 이 대상이 찍지 않는다). CI 가 Postgres 서비스를 두고 돌린다.
PG_PKGS = $(sort $(dir $(shell grep -rl --include='*_test.go' PQCOTA_TEST_DSN pkg inventory tools)))
test-pg:
	@[ -n "$$PQCOTA_TEST_DSN" ] || { echo "✗ test-pg: PQCOTA_TEST_DSN is not set; this target does not skip the Postgres tests"; exit 1; }
	@out="$$(go test -count=1 -v $(addprefix ./,$(PG_PKGS)) 2>&1)"; rc=$$?; \
	printf '%s\n' "$$out" | grep -E '^(--- (FAIL|SKIP)|FAIL|ok)'; \
	if [ $$rc -ne 0 ]; then echo "✗ test-pg: the Postgres tests failed"; printf '%s\n' "$$out" | grep -E -A5 -- '--- FAIL' | head -60; exit 1; fi; \
	if printf '%s\n' "$$out" | grep -q -- '--- SKIP'; then echo "✗ test-pg: a test was skipped; with a DSN nothing may skip"; exit 1; fi; \
	printf '%s\n' "$$out" | grep -q -- '--- PASS: TestLatestIsTheLastLoadedStateOnPostgres' || { echo "✗ test-pg: IC-S26 did not run"; exit 1; }; \
	printf '%s\n' "$$out" | grep -q -- '--- PASS: TestStartupCheckOnPostgresRoles' || { echo "✗ test-pg: IC-S28 did not run"; exit 1; }; \
	if printf '%s\n' "$$out" | grep -qF -- "$$PQCOTA_TEST_DSN"; then echo "✗ test-pg: the DSN appeared in the test output"; exit 1; fi; \
	echo "✓ Postgres tests passed (no skips, IC-S26 and IC-S28 included): $(PG_PKGS)"

# 데모 종단 검증(IC-U152). 상류 pqcota 데모를 처음부터 띄우므로 일반 make에는 넣지 않는다. 필요한 환경(PQCOTA_DIR과
# 상류 다섯 리포 · docker · go · python3)이 없으면 건너뛰지 않고 실패한다. 릴리스 전에 전용 환경에서 반드시 통과시킨다.
e2e-demo:
	go test -tags e2edemo -count=1 -timeout 60m -v ./demo/e2e/

# ── 화면 템플릿 ────────────────────────────────────────────────────────────
#
# templ이 .templ을 *_templ.go로 옮긴다. **생성물을 리포에 함께 둔다.** 그래서
# 빌드에는 생성기가 필요 없고, 이 리포를 `go get` 하는 쪽도 도구를 깔지 않는다.
# 화면(.templ)을 고친 사람만 이것을 돌리고 결과를 함께 커밋한다.
TEMPL := github.com/a-h/templ/cmd/templ@v0.3.1020

generate:
	go run $(TEMPL) generate
	go run ./tools/genpin
	go run ./tools/brandgen

# 고쳐 놓고 안 돌린 날을 잡는다. 그대로 두면 **화면은 예전 것이 뜨는데 소스는 새것**이라,
# 무엇을 보고 있는지가 어긋난다. all에 넣지 않은 것은 이것만 망을 타기 때문이다.
verify-generated:
	@go run $(TEMPL) generate
	@git diff --exit-code -- '*_templ.go' \
		|| { echo "✗ .templ 을 고치고 make generate 를 안 돌렸다. 생성물을 함께 커밋할 것"; exit 1; }
	@go run ./tools/genpin -check
	@go run ./tools/brandgen -check

# 저작권 표기 관문: 모든 파일에 저작권과 라이선스가 적혀 있는지 REUSE 명세로 잰다.
#
# 소스(.go·.sh·.py·워크플로·Makefile)는 파일 안의 SPDX 머리말로만 표기하므로, 머리말 없는 새
# 소스가 들어오면 여기서 막힌다. 문서·설정·생성물은 REUSE.toml 이 표기한다. 새 종류의 파일을
# 더했으면 REUSE.toml 에도 적는다.
#
# 도구(reuse)는 Python 이라 판을 고정한 공식 이미지로 돌린다. all 에 넣지 않은 것은 Docker 와
# 망이 있어야 하기 때문이다. verify-generated 와 같이 CI 가 따로 돌린다.
REUSE_IMAGE := fsfe/reuse:6.2.0@sha256:85462a75c0f8efda09ddd190b92816b70e7662577c8427429e11e1b9f25a992e
check-reuse:
	@docker run --rm -v "$(CURDIR)":/data:ro $(REUSE_IMAGE) lint

# ── 발행 관문 ──────────────────────────────────────────────────────────────
#
# 태그를 달기 전에 release-check, 발행한 뒤에 release-verify. 둘 다 ubuntu-dev에서 돌리고, 태그를 달거나 발행하지 않는다.
# release-check 의 요약이 발행 승인의 근거다. release-check-fast 는 종단 검증을 빼서 발행 근거가 아니다.
# release-verify 가 실패하면 릴리스를 마친 것으로 보지 않는다. 무엇을 재는지는 tools/releasecheck/의 두 스크립트 머리에 있다.
release-check:
	@VERSION="$(VERSION)" RELEASE_DATE="$(RELEASE_DATE)" bash tools/releasecheck/release-check.sh full

release-check-fast:
	@VERSION="$(VERSION)" RELEASE_DATE="$(RELEASE_DATE)" bash tools/releasecheck/release-check.sh fast

release-verify:
	@VERSION="$(VERSION)" COMMIT="$(COMMIT)" H1="$(H1)" bash tools/releasecheck/release-verify.sh

// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

// Command pqcaton-runner — 스케줄이 부르는 러너.
//
// 조립만 한다. 판단은 saas/runner 패키지에 있다.
//
//	pqcaton-runner -conf /etc/pqcaton/runner.conf
//
// 상주하지 않는다. 한 번 돌고 끝난다 — 다음은 스케줄이 부른다.
package main

import (
	"errors"
	"flag"
	"io"
	"log/slog"
	"os"

	"github.com/sntsoftgit/pqcaton/saas/runner"
)

func main() {
	conf := flag.String("conf", "/etc/pqcaton/runner.conf", "configuration file")
	flag.Parse()
	os.Exit(run(*conf, os.Stdout))
}

// run — 한 번 돌고 종료 코드를 준다. 로그를 시험에서 읽으려고 main과 갈랐다.
func run(conf string, out io.Writer) int {
	log := slog.New(slog.NewJSONHandler(out, nil))

	cfg, err := runner.LoadConfig(conf)
	if err != nil {
		// 무엇이 없는지는 말하되 토큰은 담지 않는다 — 이 줄이 로그에 남는다.
		log.Error("cannot read the configuration", "conf", conf, "err", err)
		return 2
	}

	rep, err := runner.RunOnce(cfg, runner.NewClient(cfg), log)
	if errors.Is(err, runner.ErrAlreadyRunning) {
		// **고장이 아니다.** 스케줄이 관측 시간보다 촘촘하면 정상적으로 생긴다 —
		// 다음 스케줄에 다시 온다. 다만 반복되면 간격을 다시 봐야 한다는 신호다.
		log.Info("a previous run is still going — skipping this turn")
		return 0
	}
	if err != nil {
		// **실패를 숨기지 않는다.** 실패했는데도 0으로 끝내면 스케줄러가 잘 돈 것으로 읽는다.
		log.Error("the run failed", "err", err)
		return 1
	}
	log.Info("done", "played", rep.Played, "files", rep.Files, "results", rep.Results,
		"accepted", rep.Accepted, "pending", rep.Pending,
		"enrollments", rep.Enrollments, "enrolled", rep.Enrolled, "held", rep.Held)
	return 0
}

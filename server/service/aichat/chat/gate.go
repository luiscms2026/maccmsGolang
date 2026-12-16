package chat

import (
	"context"
	"strings"
)

// maxQuestionCharsFallback is the hard cap applied when ai_search
// .max_question_chars is 0 ("site owner set no cap"), mirroring v11
// AiChatGate::deny (`0 = 站长不设上限，仍封顶 8000 字`).
const maxQuestionCharsFallback = 8000

// CaptchaVerifier checks a verify token (v11 VerifyChallengeService::check).
// The production adapter validates an X-Verify-Token challenge of a given kind
// (here always "ai_chat"); tests use a controllable fake. A nil verifier
// always rejects (fail-closed): without a verifier, an anonymous session past
// its window can never be granted captcha passage.
type CaptchaVerifier interface {
	Check(ctx context.Context, kind, token string) bool
}

// Gate implements the `POST /api/ai/chat` pre-flight decision chain
// (v11 AiChatGate::assertAllowed). The order is fixed and cheapest/most
// abusive first: enabled → empty → too long → IP rate limit → login →
// captcha → daily budget → circuit. It returns nil when the request is
// allowed, or a *Error carrying the v11 machine code, HTTP status and (for the
// rate limit) the Retry-After seconds.
type Gate struct {
	config  ConfigProvider
	limiter *AiChatLimiter
	captcha CaptchaVerifier
}

// NewGate returns a Gate backed by config, limiter and captcha. A nil config
// fails closed (disabled); a nil captcha always rejects anonymous sessions
// past their window.
func NewGate(config ConfigProvider, limiter *AiChatLimiter, captcha CaptchaVerifier) *Gate {
	if config == nil {
		config = func() Config { return Config{} }
	}
	return &Gate{config: config, limiter: limiter, captcha: captcha}
}

// AssertAllowed runs the decision chain for one request. question is the raw
// question, ip the resolved client IP, loggedIn whether a member (Bearer) was
// resolved, verifyToken the X-Verify-Token header (empty when absent). A nil
// return means allowed.
func (g *Gate) AssertAllowed(ctx context.Context, question, ip string, loggedIn bool, verifyToken string) error {
	cfg := g.config()

	if !cfg.Enabled {
		return ErrDisabled
	}

	question = strings.TrimSpace(question)
	if question == "" {
		return ErrEmptyQuestion
	}

	maxChars := cfg.MaxQuestionChars
	if maxChars <= 0 {
		maxChars = maxQuestionCharsFallback
	}
	if runeLen(question) > maxChars {
		return ErrTooLong
	}

	if g.limiter != nil {
		allowed, retry, err := g.limiter.checkHit(ctx, cfg, ip)
		if err != nil {
			return ErrCircuitOpen
		}
		if !allowed {
			return &Error{Code: CodeTooManyRequests, Status: 429, RetryAfter: int(retry)}
		}
	}

	if !loggedIn {
		if cfg.RequireLogin {
			return ErrLoginRequired
		}
		if g.limiter != nil {
			allowed, _, err := g.limiter.checkSession(ctx, cfg, ip)
			if err != nil {
				return ErrCircuitOpen
			}
			if !allowed && !g.checkCaptcha(ctx, verifyToken) {
				return ErrCaptchaRequired
			}
		}
	}

	if g.limiter != nil {
		allowed, err := g.limiter.checkDailyBudget(ctx, cfg)
		if err != nil {
			return ErrCircuitOpen
		}
		if !allowed {
			return ErrDailyExceeded
		}

		closed, err := g.limiter.checkCircuit(ctx, cfg)
		if err != nil {
			return ErrCircuitOpen
		}
		if !closed {
			return ErrCircuitOpen
		}
	}

	return nil
}

// checkCaptcha consults the verifier for a token of kind "ai_chat". An empty
// token is always rejected.
func (g *Gate) checkCaptcha(ctx context.Context, token string) bool {
	if token == "" {
		return false
	}
	if g.captcha == nil {
		return false
	}
	return g.captcha.Check(ctx, "ai_chat", token)
}

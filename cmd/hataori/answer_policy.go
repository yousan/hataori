package main

import (
	"github.com/yousan/hataori/internal/chat"
	"github.com/yousan/hataori/internal/instance"
)

// configureAnswerPolicies is separate from scope discovery: policy follows
// the source scope even when its conversation is displayed by another client.
func configureAnswerPolicies(fe *chat.FrontEnd, cfg *instance.Config) {
	fe.AnswerPolicies = map[string]chat.AnswerPolicy{}
	for _, s := range cfg.Scopes {
		if sv := s.Supervisor; sv != nil {
			fe.AnswerPolicies[s.Key] = chat.AnswerPolicy{
				RequireMention:             sv.RequireMention,
				RequireMentionInThreads:    sv.RequireMentionInThreads,
				RequireMentionInOwnThreads: sv.RequireMentionInOwnThreads,
				IgnoreOtherMentions:        sv.IgnoreOtherMentions,
				PrivateThreads:             sv.PrivateThreads,
			}
		}
	}
}

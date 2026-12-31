package mcp

import "github.com/teslashibe/mcptool"

type Provider struct{}

func (Provider) Platform() string { return "instagram" }

func (Provider) Tools() []mcptool.Tool {
	out := make([]mcptool.Tool, 0,
		len(userTools)+
			len(accountTools)+
			len(postTools)+
			len(commentTools)+
			len(followerTools)+
			len(hashtagTools)+
			len(locationTools)+
			len(storyTools)+
			len(publishingTools)+
			len(searchTools)+
			len(directTools)+
			len(listTools)+
			len(observabilityTools),
	)
	out = append(out, userTools...)
	out = append(out, accountTools...)
	out = append(out, postTools...)
	out = append(out, commentTools...)
	out = append(out, followerTools...)
	out = append(out, hashtagTools...)
	out = append(out, locationTools...)
	out = append(out, storyTools...)
	out = append(out, publishingTools...)
	out = append(out, searchTools...)
	out = append(out, directTools...)
	out = append(out, listTools...)
	out = append(out, observabilityTools...)
	return out
}

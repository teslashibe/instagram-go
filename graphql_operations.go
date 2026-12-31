package instagram

type graphqlOperation struct {
	FriendlyName string
	DocID        string
}

var (
	opProfilePageContent    = graphqlOperation{"PolarisProfilePageContentQuery", "29442174885450179"}
	opProfilePosts          = graphqlOperation{"PolarisProfilePostsQuery", "40778511785128035"}
	opProfileReelsTab       = graphqlOperation{"PolarisProfileReelsTabContentQuery", "40699992612978096"}
	opProfileTaggedTab      = graphqlOperation{"PolarisProfileTaggedTabContentQuery", "29227352333627053"}
	opProfileHighlightsTray = graphqlOperation{"PolarisProfileStoryHighlightsTrayContentQuery", "29801247896135976"}
	opProfileSuggestedUsers = graphqlOperation{"PolarisProfileSuggestedUsersWithPreloadableQuery", "27929823133325729"}
	opStoryTray             = graphqlOperation{"PolarisStoriesV3TrayContainerQuery", "29465116139805364"}
	opStoryGallery          = graphqlOperation{"PolarisStoriesV3ReelPageGalleryQuery", "29558612610465144"}
	opPostRoot              = graphqlOperation{"PolarisPostRootQuery", "29641731862165017"}
	opPostComments          = graphqlOperation{"PolarisPostCommentsContainerQuery", "40763818639930412"}
	opPostChildComments     = graphqlOperation{"PolarisPostChildCommentsQuery", "29378384245117695"}
	opPostLikedBy           = graphqlOperation{"PolarisPostLikedByListDialogQuery", "28992206833783970"}
	opCommentLikers         = graphqlOperation{"PolarisCommentLikeListsFetchPageQuery", "29668619042731638"}
	opSearchBox             = graphqlOperation{"PolarisSearchBoxRefetchableQuery", "27706427925724183"}
	opKeywordSearch         = graphqlOperation{"PolarisKeywordSearchExplorePageRelayQuery", "29404914069173580"}
	opHashtagHeader         = graphqlOperation{"PolarisHashtagHeaderActionButtonsQuery", "35337906325853853"}
	opLocationTab           = graphqlOperation{"PolarisLocationPageTabContentQuery_connection", "29867412702944192"}
	opDirectInbox           = graphqlOperation{"PolarisDirectInboxQuery", "30563328429957804"}
	opDirectThread          = graphqlOperation{"IGDThreadDetailQuery", "29373939912287140"}
	opSavedPosts            = graphqlOperation{"PolarisProfileSavedTabContentQuery", "27584326974521636"}
	opActivityFeed          = graphqlOperation{"PolarisActivityFeedStoriesViewQuery", "30281658671436529"}
	opEditProfileSettings   = graphqlOperation{"PolarisSettingsElevationEditProfilePageQuery", "27683469494656481"}

	opFeedTimeline = graphqlOperation{"PolarisFeedTimelineRootV2Query", "28928113773532628"}

	mutLike           = graphqlOperation{"usePolarisLikeMediaXIGLikeMutation", "29239450962377927"}
	mutUnlike         = graphqlOperation{"usePolarisLikeMediaXIGUnlikeMutation", "29985658267787028"}
	mutSave           = graphqlOperation{"usePolarisSaveMediaSaveMutation", "27365486596441074"}
	mutUnsave         = graphqlOperation{"usePolarisSaveMediaUnsaveMutation", "27371251859134880"}
	mutPostComment    = graphqlOperation{"PolarisPostCommentInputRevampedMutation", "29086430320952860"}
	mutCommentLike    = graphqlOperation{"usePolarisCommentLikeMutation", "25746541371686622"}
	mutDeleteComment  = graphqlOperation{"PolarisPostDeleteCommentMutation", "27034318419564986"}
	mutFollow         = graphqlOperation{"usePolarisFollowMutation", "26508036048874888"}
	mutUnfollow       = graphqlOperation{"usePolarisUnfollowMutation", "27789106940691111"}
	mutBlock          = graphqlOperation{"usePolarisBlockManyMutation", "29556363407323540"}
	mutUnblock        = graphqlOperation{"usePolarisUnblockMutation", "29710869278598411"}
	mutMutePosts      = graphqlOperation{"usePolarisMutePostsMutation", "36105467102431300"}
	mutUnmutePosts    = graphqlOperation{"usePolarisUnmutePostsMutation", "26763085236678376"}
	mutDirectTextSend = graphqlOperation{"IGDirectTextSendMutation", "28737274835943013"}
	mutStorySeen      = graphqlOperation{"PolarisStoriesV3SeenMutation", "26234228992942885"}
)

func pv(name string, value bool) map[string]any {
	return map[string]any{"__relay_internal__pv__" + name + "relayprovider": value}
}

func mergeVars(maps ...map[string]any) map[string]any {
	out := make(map[string]any)
	for _, m := range maps {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

func mergeVarsList(base map[string]any, more []map[string]any) map[string]any {
	out := base
	for _, m := range more {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

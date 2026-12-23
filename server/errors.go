package main

import "github.com/mattermost/mattermost/server/public/model"

var (
	NotAuthorizedError = &model.AppError{
		Id:         "not_authorized",
		Message:    "Not authorized",
		StatusCode: 401,
		Where:      PluginId,
	}

	UserNotFound = &model.AppError{
		Id:         "user_not_found",
		Message:    "User not found",
		StatusCode: 404,
		Where:      PluginId,
	}

	EventNotFound = &model.AppError{
		Id:         "event_not_found",
		Message:    "Event not found",
		StatusCode: 404,
		Where:      PluginId,
	}

	InvalidRequestParams = &model.AppError{
		Id:         "invalid_or_missing_request_params",
		Message:    "Invalid or missing parameters in URL or request body",
		StatusCode: 400,
		Where:      PluginId,
	}

	CantCreateEvent = &model.AppError{
		Id:         "cant_create_event",
		Message:    "Can't create new event",
		StatusCode: 500,
		Where:      PluginId,
	}

	CantRemoveEvent = &model.AppError{
		Id:         "cant_remove_event",
		Message:    "Can't remove event",
		StatusCode: 500,
		Where:      PluginId,
	}

	CantUpdateEvent = &model.AppError{
		Id:         "cant_update_event",
		Message:    "Can't update event",
		StatusCode: 500,
		Where:      PluginId,
	}

	Forbidden = &model.AppError{
		Id:         "forbidden",
		Message:    "You are not allowed to do that",
		StatusCode: 403,
		Where:      PluginId,
	}

	ChannelRequired = &model.AppError{
		Id:         "channel_required",
		Message:    "Pick a channel for a channel-visible event",
		StatusCode: 400,
		Where:      PluginId,
	}

	TeamRequired = &model.AppError{
		Id:         "team_required",
		Message:    "A team-visible event needs a team",
		StatusCode: 400,
		Where:      PluginId,
	}

	CantMakeMigration = &model.AppError{
		Id:         "cant_make_migration",
		Message:    "cant_make_migration",
		StatusCode: 500,
		Where:      PluginId,
	}

	SomethingWentWrong = &model.AppError{
		Id:         "something_went_wrong",
		Message:    "Something went wrong",
		StatusCode: 500,
		Where:      PluginId,
	}
)

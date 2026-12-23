import {GlobalState} from 'mattermost-redux/types/store';
import {UserProfile} from 'mattermost-redux/types/users';

import {id as PluginId} from './manifest';
import {CalendarSettings} from './types/settings';
import {CalendarEventNotification, SelectedEventTime} from './types/event';

interface PluginState {
    selectEventModal: {event?: {id?: string; start?: any; end?: any}};
    toggleEventModal: {isOpen: boolean};
    calendarSettings: CalendarSettings;
    eventNotification: CalendarEventNotification;
    membersAddedInEvent: UserProfile[];
    selectedEventTime: SelectedEventTime;
}

// Plugin reducers are mounted by the webapp under a key of their own, which its types don't know.
const pluginState = (state: GlobalState) => (state as unknown as Record<string, PluginState>)[`plugins-${PluginId}`];

export const selectSelectedEvent = (state: GlobalState) => pluginState(state).selectEventModal;
export const selectIsOpenEventModal = (state: GlobalState) => pluginState(state).toggleEventModal.isOpen;
export const getCalendarSettings = (state: GlobalState): CalendarSettings => pluginState(state).calendarSettings;
export const getEventNotification = (state: GlobalState) => pluginState(state).eventNotification;
export const getMembersAddedInEvent = (state: GlobalState) => pluginState(state).membersAddedInEvent;
export const getSelectedEventTime = (state: GlobalState) => pluginState(state).selectedEventTime;

import {Client4} from 'mattermost-redux/client';

import {UserProfile} from 'mattermost-redux/types/users';

import getSiteURL from 'components/utils';

import {id as PluginId} from './manifest';
import {CalendarSettings} from './types/settings';

export declare type ICalTokenResponse = {
    token?: string;
    url?: string;
    caldavUrl?: string;
    enabled: boolean;
}

export declare type GetEventResponse = {
    id: string;
    title: string;
    start: string;
    end: string;
    attendees: UserProfile[];
    created: string;
    owner: string;
    channel?: string;
    recurrence: string;
    color?: string
    description: string;
    team: string
    visibility: string
    alert: string
}

export declare type GetEventsResponse = {
    id: string;
    title: string;
    start: string;
    end: string;
    created: string;
    owner: string;
    color?: string;
}
export declare type RemoveEventResponse = {
    success: boolean
}

export declare type UsersScheduleEvent = {
    start: string;
    end: string;
    duration: number;
}

export declare type UsersScheduleResponse = {
    users: Record<string, UsersScheduleEvent[]>
    available_times: string[]
}

export declare type SignupSlot = {
    id: string
    category: string
    label: string
    needed: number
    taken: number
    claims: {id: string, name: string, onBehalf: string, note: string, qty: number, waitlisted: boolean, mine: boolean}[]
}

export declare type EventSignups = {
    sheet: {id: string, slots: SignupSlot[]} | null
    canCreate: boolean
    templates: {id: string, name: string}[]
}

export declare type NewSheet = {

    // The clicked occurrence of a repeating event.
    at?: string
    channel_id: string
    template: string
    slots: string
}

export declare type NewClaim = {
    slot_id: string
    qty: number
    note: string
    for: string

    // What to do when only part of the claim fits.
    if_short?: 'take' | 'wait'
}

export declare type NewPoll = {
    channel_id: string
    title: string
    description: string
    options: string
    deadline: string
    must_attend: string[]
}

export declare type CreatePollResponse = {
    data?: {id: string}
    errors?: Record<string, string>
    message?: string
}

export declare type ApiResponse<Type> = {
    data: Type
}

export declare class ApiClientInterface {
    static getEventById(event: string): Promise<GetEventResponse>

    static getEvents(): Promise<GetEventsResponse>

    static createEvent(title: string, start: string, end: string, attendees: string[]): Promise<GetEventResponse>
}

async function signupRequest(path: string, method: string, body?: unknown) {
    const response = await fetch(
        getSiteURL() + `/plugins/${PluginId}${path}`,
        Client4.getOptions({
            method,
            headers: {
                'Content-Type': 'application/json',
            },
            body: body ? JSON.stringify(body) : undefined,
        }),
    );
    return response.json();
}

export class ApiClient implements ApiClientInterface {
    static async getEventById(event: string): Promise<ApiResponse<GetEventResponse>> {
        const response = await fetch(
            getSiteURL() + `/plugins/${PluginId}/events/${event}`,
            Client4.getOptions({
                method: 'GET',
                headers: {
                    'Content-Type': 'application/json',
                },

            }),
        );
        const data = await response.json();
        // eslint-disable-next-line no-negated-condition
        if (data.data.attendees != null) {
            if (data.data.attendees.length > 0) {
                const users = await this.getUsersByIds(data.data.attendees);
                data.data.attendees = users;
            }
        } else {
            data.data.attendees = [];
        }

        return data;
    }

    static async getEvents(): Promise<GetEventsResponse> {
        throw new Error('Method not implemented.');
    }

    static async removeEvent(event: string): Promise<ApiResponse<RemoveEventResponse>> {
        const response = await fetch(
            getSiteURL() + `/plugins/${PluginId}/events/${event}`,
            Client4.getOptions({
                method: 'DELETE',
                headers: {
                    'Content-Type': 'application/json',
                },

            }),
        );
        const data = await response.json();
        return data;
    }

    static async getUsersByIds(users: string[]): Promise<UserProfile[]> {
        const response = await fetch(
            getSiteURL() + '/api/v4/users/ids',
            Client4.getOptions({
                method: 'POST',
                headers: {
                    'Content-Type': 'application/json',
                },
                body: JSON.stringify(users),

            }),
        );
        const data = await response.json();
        return data;
    }

    static async createEvent(
        title: string,
        start: string,
        end: string,
        attendees: string[],
        description: string,
        team: string,
        visibility: string,
        channel?: string,
        recurrence?: string,
        color?: string,
        alert?: string,
    ): Promise<ApiResponse<GetEventResponse>> {
        const response = await fetch(
            getSiteURL() + `/plugins/${PluginId}/events`,
            Client4.getOptions({
                method: 'POST',
                headers: {
                    'Content-Type': 'application/json',
                },
                body: JSON.stringify({
                    title,
                    start,
                    end,
                    attendees,
                    description,
                    team,
                    visibility,
                    channel,
                    recurrence,
                    color,
                    alert,
                }),
            }),
        );
        const data = await response.json();
        return data;
    }

    static async updateEvent(
        id: string,
        title: string,
        start: string,
        end: string,
        attendees: string[],
        description: string,
        team: string,
        visibility: string,
        channel?: string,
        recurrence?: string,
        color?: string,
        alert?: string,
    ): Promise<ApiResponse<GetEventResponse>> {
        const response = await fetch(
            getSiteURL() + `/plugins/${PluginId}/events`,
            Client4.getOptions({
                method: 'PUT',
                headers: {
                    'Content-Type': 'application/json',
                },
                body: JSON.stringify({
                    id,
                    title,
                    start,
                    end,
                    attendees,
                    description,
                    team,
                    visibility,
                    channel,
                    recurrence,
                    color,
                    alert,
                }),
            }),
        );
        const data = await response.json();
        return data;
    }

    static async getCalendarSettings(): Promise<CalendarSettings> {
        const response = await fetch(
            getSiteURL() + `/plugins/${PluginId}/settings`,
            Client4.getOptions({
                method: 'GET',
                headers: {
                    'Content-Type': 'application/json',
                },
            }),
        );
        const data = await response.json();
        return data.data;
    }

    static async createPoll(poll: NewPoll): Promise<CreatePollResponse> {
        const response = await fetch(
            getSiteURL() + `/plugins/${PluginId}/polls`,
            Client4.getOptions({
                method: 'POST',
                headers: {
                    'Content-Type': 'application/json',
                },
                body: JSON.stringify(poll),
            }),
        );
        return response.json();
    }

    static async getEventSignups(eventId: string, at?: string): Promise<ApiResponse<EventSignups>> {
        const query = at ? '?' + new URLSearchParams({at}) : '';
        return signupRequest(`/events/${eventId}/signup${query}`, 'GET');
    }

    static async getSheetTemplates(): Promise<ApiResponse<{id: string, name: string}[]>> {
        return signupRequest('/signup/templates', 'GET');
    }

    static async createSheet(eventId: string, sheet: NewSheet): Promise<ApiResponse<{id: string}>> {
        return signupRequest(`/events/${eventId}/signup`, 'POST', sheet);
    }

    static async createClaim(sheetId: string, claim: NewClaim): Promise<ApiResponse<{waitlisted: boolean}> & {message?: string, open?: number}> {
        return signupRequest(`/signups/${sheetId}/claims`, 'POST', claim);
    }

    static async removeClaim(sheetId: string, claimId: string): Promise<ApiResponse<{removed: boolean}>> {
        return signupRequest(`/signups/${sheetId}/claims/${claimId}`, 'DELETE');
    }

    static async getUsersSchedule(users: string[], start: string, end: string, slotTime: number): Promise<UsersScheduleResponse> {
        const response = await fetch(
            getSiteURL() + `/plugins/${PluginId}/schedule?` + new URLSearchParams({
                users: users.join(','),
                slot_time: slotTime.toString(),
                start,
                end,
            }),
            Client4.getOptions({
                method: 'GET',
                headers: {
                    'Content-Type': 'application/json',
                },
            }),
        );
        const data = await response.json();
        return data.data;
    }

    static async updateCalendarSettings(settings: CalendarSettings): Promise<CalendarSettings> {
        const response = await fetch(
            getSiteURL() + `/plugins/${PluginId}/settings`,
            Client4.getOptions({
                method: 'PUT',
                headers: {
                    'Content-Type': 'application/json',
                },
                body: JSON.stringify({
                    isOpenCalendarLeftBar: settings.isOpenCalendarLeftBar,
                    firstDayOfWeek: settings.firstDayOfWeek,
                    hideNonWorkingDays: settings.hideNonWorkingDays,
                }),
            }),
        );
        const data = await response.json();
        return data.data;
    }

    static async getICalToken(): Promise<ICalTokenResponse> {
        const response = await fetch(
            getSiteURL() + `/plugins/${PluginId}/ical/token`,
            Client4.getOptions({
                method: 'GET',
                headers: {
                    'Content-Type': 'application/json',
                },
            }),
        );
        const data = await response.json();
        return data.data;
    }

    static async generateICalToken(): Promise<ICalTokenResponse> {
        const response = await fetch(
            getSiteURL() + `/plugins/${PluginId}/ical/token`,
            Client4.getOptions({
                method: 'POST',
                headers: {
                    'Content-Type': 'application/json',
                },
            }),
        );
        const data = await response.json();
        return data.data;
    }

    static async revokeICalToken(): Promise<ICalTokenResponse> {
        const response = await fetch(
            getSiteURL() + `/plugins/${PluginId}/ical/token`,
            Client4.getOptions({
                method: 'DELETE',
                headers: {
                    'Content-Type': 'application/json',
                },
            }),
        );
        const data = await response.json();
        return data.data;
    }
}
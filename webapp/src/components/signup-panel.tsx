import React, {useCallback, useEffect, useState} from 'react';

import {useSelector} from 'react-redux';

import {Button, Field, Input, Select, Textarea} from '@fluentui/react-components';

import {Client4} from 'mattermost-redux/client';
import {Channel} from 'mattermost-redux/types/channels';
import {getCurrentTeamId} from 'mattermost-redux/selectors/entities/teams';

import {ApiClient, EventSignups} from '../client';

const emptyClaim = {slot: '', qty: '1', note: '', onBehalf: ''};

// A sheet being set up. An empty channel means the event's own.
export type SheetDraft = {channel: string, template: string, slots: string};
export const emptySheetDraft: SheetDraft = {channel: '', template: 'sunday', slots: ''};

// useMyChannels lists the channels a sheet can be posted in.
const useMyChannels = (wanted: boolean) => {
    const currentTeamId = useSelector(getCurrentTeamId);
    const [channels, setChannels] = useState<Channel[]>([]);
    const [failed, setFailed] = useState(false);
    useEffect(() => {
        if (!wanted) {
            return;
        }
        const load = async () => {
            const teamId = currentTeamId || (await Client4.getMyTeams())[0]?.id;
            const mine: Channel[] = await Client4.getMyChannels(teamId);
            setChannels(mine.filter((c) => !c.delete_at && (c.type === 'O' || c.type === 'P')));
            setFailed(false);
        };
        load().catch(() => setFailed(true));
    }, [wanted, currentTeamId]);
    return {channels, failed};
};

// The channel a draft will post in, or '' if one still has to be picked.
const draftChannel = (draft: SheetDraft, eventChannel: string | undefined, channels: Channel[]) => {
    const wanted = draft.channel || eventChannel || '';
    return channels.some((c) => c.id === wanted) ? wanted : '';
};

// What stops a draft being posted, in words; '' if nothing does.
const draftProblem = (draft: SheetDraft, channel: string) => {
    if (!channel) {
        return 'Pick a channel under "Post it in".';
    }
    if (draft.template === 'none' && !draft.slots.trim()) {
        return 'A blank sheet needs at least one slot under "Add slots".';
    }
    return '';
};

type SheetFieldsProps = {
    draft: SheetDraft
    channel: string
    channels: Channel[]
    templates: {id: string, name: string}[]
    onChange: (draft: SheetDraft) => void
};

const SheetFields = ({draft, channel, channels, templates, onChange}: SheetFieldsProps) => (
    <>
        <Field label='Post it in'>
            <Select
                value={channel}
                onChange={(event, data) => onChange({...draft, channel: data.value})}
            >
                <option value=''>Pick a channel</option>
                {channels.map((c) => (
                    <option
                        key={c.id}
                        value={c.id}
                    >{c.display_name}</option>
                ))}
            </Select>
        </Field>
        <Field label='Start from'>
            <Select
                value={draft.template}
                onChange={(event, data) => onChange({...draft, template: data.value})}
            >
                {templates.map((t) => (
                    <option
                        key={t.id}
                        value={t.id}
                    >{t.name}</option>
                ))}
                <option value='none'>Blank</option>
            </Select>
        </Field>
        <Field
            label={draft.template === 'none' ? 'Add slots' : 'Add slots (optional)'}
            hint='One per line, like Sides: Salad x2'
        >
            <Textarea
                value={draft.slots}
                onChange={(event, data) => onChange({...draft, slots: data.value})}
            />
        </Field>
    </>
);

type NewSheetSectionProps = {

    // null until the person asks for a sheet.
    draft: SheetDraft | null
    eventChannel?: string
    onChange: (draft: SheetDraft | null, problem: string, channel: string) => void
};

// NewSheetSection is for an event that isn't saved yet: the sheet is made on Save.
export const NewSheetSection = ({draft, eventChannel, onChange}: NewSheetSectionProps) => {
    const {channels, failed} = useMyChannels(draft !== null);
    const [templates, setTemplates] = useState<{id: string, name: string}[]>([]);
    useEffect(() => {
        ApiClient.getSheetTemplates().then((result) => setTemplates(result.data || []));
    }, []);

    const channel = draft ? draftChannel(draft, eventChannel, channels) : '';
    let problem = draft ? draftProblem(draft, channel) : '';
    if (failed) {
        problem = 'Couldn\'t load your channels. Remove the sheet to save the event without it.';
    }

    // Keeps the form's Save button in step, including when the event's channel changes.
    useEffect(() => {
        onChange(draft, problem, channel);
    }, [draft, problem, channel]);

    return (
        <div className='signup-panel'>
            <h4>Sign-up sheet</h4>
            {draft ? (
                <>
                    <SheetFields
                        draft={draft}
                        channel={channel}
                        channels={channels}
                        templates={templates}
                        onChange={(next) => onChange(next, problem, channel)}
                    />
                    <div>{problem || 'The sheet will be posted when you click Save.'}</div>
                    <Button onClick={() => onChange(null, '', '')}>Don&apos;t add a sheet</Button>
                </>
            ) : (
                <Button onClick={() => onChange(emptySheetDraft, '', '')}>Add sign-up sheet</Button>
            )}
        </div>
    );
};

// SignupPanel shows an event's sign-up sheet. Swapping and messaging happen in chat.
// at is the start of the clicked occurrence, so a repeating event shows that date's sheet.
const SignupPanel = ({eventId, at, eventChannel}: {eventId: string, at?: string, eventChannel?: string}) => {
    const [signups, setSignups] = useState<EventSignups | null>(null);
    const [sheetForm, setSheetForm] = useState<SheetDraft>(emptySheetDraft);
    const [claim, setClaim] = useState(emptyClaim);
    const [message, setMessage] = useState('');
    const [isSaving, setIsSaving] = useState(false);

    // How many are left, when the last claim didn't fit whole.
    const [left, setLeft] = useState(0);

    const load = useCallback(async () => {
        const result = await ApiClient.getEventSignups(eventId, at);
        setSignups(result.data || null);
    }, [eventId, at]);

    useEffect(() => {
        setMessage('');
        setClaim(emptyClaim);
        setLeft(0);
        load();
    }, [load]);

    const {channels, failed} = useMyChannels(Boolean(signups?.canCreate && !signups.sheet));

    const act = async (request: Promise<{data?: unknown, message?: string}>, done = '') => {
        setIsSaving(true);
        const result = await request;
        setMessage(result.data ? done : result.message || 'Something went wrong.');
        await load();
        setIsSaving(false);
        return Boolean(result.data);
    };

    if (!signups) {
        return null;
    }

    const sheet = signups.sheet;
    if (!sheet) {
        if (!signups.canCreate) {
            return null;
        }
        const channel = draftChannel(sheetForm, eventChannel, channels);
        const problem = failed ? 'Couldn\'t load your channels.' : draftProblem(sheetForm, channel);
        return (
            <div className='signup-panel'>
                <h4>Sign-up sheet</h4>
                <SheetFields
                    draft={sheetForm}
                    channel={channel}
                    channels={channels}
                    templates={signups.templates}
                    onChange={setSheetForm}
                />
                <div>{problem || message}</div>
                <Button
                    disabled={isSaving || Boolean(problem)}
                    onClick={() => act(ApiClient.createSheet(eventId, {
                        at,
                        channel_id: channel,
                        template: sheetForm.template,
                        slots: sheetForm.slots,
                    }))}
                >Add sign-up sheet</Button>
            </div>
        );
    }

    const change = (next: typeof emptyClaim) => {
        setClaim(next);
        setLeft(0);
    };

    const save = async (ifShort?: 'take' | 'wait') => {
        setIsSaving(true);
        const result = await ApiClient.createClaim(sheet.id, {
            slot_id: claim.slot,
            qty: Number(claim.qty),
            note: claim.note,
            for: claim.onBehalf,
            if_short: ifShort,
        });
        setMessage(result.data ? '' : result.message || 'Something went wrong.');
        setLeft(result.data ? 0 : result.open || 0);
        if (result.data) {
            setClaim(emptyClaim);
        }
        await load();
        setIsSaving(false);
    };

    return (
        <div className='signup-panel'>
            <h4>Sign-up sheet</h4>
            {sheet.slots.map((slot) => (
                <div key={slot.id}>
                    <strong>{`${slot.category}: ${slot.label}`}</strong>{` ${slot.taken}/${slot.needed}`}
                    {slot.claims.map((c) => (
                        <div
                            key={c.id}
                            className='signup-claim'
                        >
                            <span>
                                {c.onBehalf ? `${c.onBehalf} (via ${c.name})` : c.name}
                                {` ×${c.qty}`}
                                {c.note ? ` — ${c.note}` : ''}
                                {c.waitlisted ? ' (waitlist)' : ''}
                            </span>
                            {c.mine && (
                                <Button
                                    size='small'
                                    appearance='subtle'
                                    disabled={isSaving}
                                    onClick={() => act(ApiClient.removeClaim(sheet.id, c.id))}
                                >Drop</Button>
                            )}
                        </div>
                    ))}
                </div>
            ))}
            <Field label='Sign up for'>
                <Select
                    value={claim.slot}
                    onChange={(event, data) => change({...claim, slot: data.value})}
                >
                    <option value=''>Pick a slot</option>
                    {sheet.slots.map((slot) => (
                        <option
                            key={slot.id}
                            value={slot.id}
                        >{`${slot.label}${slot.taken >= slot.needed ? ' (full, joins waitlist)' : ''}`}</option>
                    ))}
                </Select>
            </Field>
            <Field label='How many'>
                <Input
                    type='number'
                    min={1}
                    value={claim.qty}
                    onChange={(event, data) => change({...claim, qty: data.value})}
                />
            </Field>
            <Field label='Note (optional)'>
                <Input
                    value={claim.note}
                    onChange={(event, data) => change({...claim, note: data.value})}
                />
            </Field>
            <Field label='For someone else (optional)'>
                <Input
                    value={claim.onBehalf}
                    onChange={(event, data) => change({...claim, onBehalf: data.value})}
                />
            </Field>
            <div>{message}</div>
            {left > 0 ? (
                <div>
                    <Button
                        appearance='primary'
                        disabled={isSaving}
                        onClick={() => save('take')}
                    >{`Take ${left}`}</Button>
                    <Button
                        disabled={isSaving}
                        onClick={() => save('wait')}
                    >Join the waitlist</Button>
                </div>
            ) : (
                <Button
                    disabled={isSaving || !claim.slot}
                    onClick={() => save()}
                >Sign up</Button>
            )}
        </div>
    );
};

export default SignupPanel;

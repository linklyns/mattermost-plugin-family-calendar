import React, {useCallback, useEffect, useState} from 'react';

import {useSelector} from 'react-redux';

import {Button, Field, Input, Select, Textarea} from '@fluentui/react-components';

import {Client4} from 'mattermost-redux/client';
import {Channel} from 'mattermost-redux/types/channels';
import {getCurrentTeamId} from 'mattermost-redux/selectors/entities/teams';

import {ApiClient, EventSignups} from '../client';

const emptyClaim = {slot: '', qty: '1', note: '', onBehalf: ''};

// SignupPanel shows an event's sign-up sheet. Swapping and messaging happen in chat.
// at is the start of the clicked occurrence, so a repeating event shows that date's sheet.
const SignupPanel = ({eventId, at}: {eventId: string, at?: string}) => {
    const currentTeamId = useSelector(getCurrentTeamId);
    const [signups, setSignups] = useState<EventSignups | null>(null);
    const [channels, setChannels] = useState<Channel[]>([]);
    const [sheetForm, setSheetForm] = useState({channel: '', template: 'sunday', slots: ''});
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

    const canCreate = Boolean(signups?.canCreate);
    useEffect(() => {
        if (!canCreate) {
            return;
        }
        const loadChannels = async () => {
            const teamId = currentTeamId || (await Client4.getMyTeams())[0]?.id;
            const mine: Channel[] = await Client4.getMyChannels(teamId);
            setChannels(mine.filter((c) => !c.delete_at && (c.type === 'O' || c.type === 'P')));
        };
        loadChannels().catch(() => setMessage('Couldn\'t load your channels.'));
    }, [canCreate, currentTeamId]);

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
        return (
            <div className='signup-panel'>
                <h4>Sign-up sheet</h4>
                <Field label='Post it in'>
                    <Select
                        value={sheetForm.channel}
                        onChange={(event, data) => setSheetForm({...sheetForm, channel: data.value})}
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
                        value={sheetForm.template}
                        onChange={(event, data) => setSheetForm({...sheetForm, template: data.value})}
                    >
                        {signups.templates.map((t) => (
                            <option
                                key={t.id}
                                value={t.id}
                            >{t.name}</option>
                        ))}
                        <option value='none'>Blank</option>
                    </Select>
                </Field>
                <Field
                    label='Add slots (optional)'
                    hint='One per line, like Sides: Salad x2'
                >
                    <Textarea
                        value={sheetForm.slots}
                        onChange={(event, data) => setSheetForm({...sheetForm, slots: data.value})}
                    />
                </Field>
                <div>{message}</div>
                <Button
                    disabled={isSaving || !sheetForm.channel}
                    onClick={() => act(ApiClient.createSheet(eventId, {
                        at,
                        channel_id: sheetForm.channel,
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

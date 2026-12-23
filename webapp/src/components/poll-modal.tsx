import React, {useEffect, useState} from 'react';

import {useSelector} from 'react-redux';

import {
    Button,
    Checkbox,
    Dialog,
    DialogActions,
    DialogBody,
    DialogContent,
    DialogSurface,
    DialogTitle,
    Field,
    Input,
    Select,
    Textarea,
} from '@fluentui/react-components';

import {Client4} from 'mattermost-redux/client';
import {Channel} from 'mattermost-redux/types/channels';
import {UserProfile} from 'mattermost-redux/types/users';
import {getCurrentTeamId} from 'mattermost-redux/selectors/entities/teams';

import {ApiClient} from '../client';

interface PollModalProps {
    open: boolean
    onClose: () => void
}

const emptyForm = {channel: '', title: '', description: '', options: '', deadline: '', mustAttend: [] as string[]};

const PollModal = (props: PollModalProps) => {
    const currentTeamId = useSelector(getCurrentTeamId);
    const [form, setForm] = useState(emptyForm);
    const [channels, setChannels] = useState<Channel[]>([]);
    const [members, setMembers] = useState<UserProfile[]>([]);
    const [errors, setErrors] = useState<Record<string, string>>({});
    const [isSaving, setIsSaving] = useState(false);

    const change = (values: Partial<typeof emptyForm>) => setForm((current) => ({...current, ...values}));

    useEffect(() => {
        if (!props.open) {
            return;
        }
        const load = async () => {
            // There is no current team when the calendar is opened directly.
            const teamId = currentTeamId || (await Client4.getMyTeams())[0]?.id;
            const mine: Channel[] = await Client4.getMyChannels(teamId);
            setChannels(mine.filter((c) => !c.delete_at && (c.type === 'O' || c.type === 'P')));
        };
        load().catch(() => setErrors({channel: 'Couldn\'t load your channels.'}));
    }, [props.open, currentTeamId]);

    useEffect(() => {
        setMembers([]);
        change({mustAttend: []});
        if (form.channel) {
            Client4.getProfilesInChannel(form.channel, 0, 200).then((users: UserProfile[]) => {
                setMembers(users.filter((u) => !u.is_bot && !u.delete_at));
            }).catch(() => setErrors({must_attend: 'Couldn\'t load the channel\'s members.'}));
        }
    }, [form.channel]);

    const close = () => {
        setForm(emptyForm);
        setErrors({});
        props.onClose();
    };

    const save = async () => {
        if (!form.channel) {
            setErrors({channel: 'Pick a channel.'});
            return;
        }
        setIsSaving(true);
        const result = await ApiClient.createPoll({
            channel_id: form.channel,
            title: form.title,
            description: form.description,
            options: form.options,
            deadline: form.deadline,
            must_attend: form.mustAttend,
        });
        setIsSaving(false);
        if (result.data) {
            close();
            return;
        }
        setErrors(result.errors || {title: result.message || 'Something went wrong'});
    };

    return (
        <Dialog
            open={props.open}
            onOpenChange={(event, data) => {
                if (!data.open) {
                    close();
                }
            }}
        >
            <DialogSurface>
                <DialogBody>
                    <DialogTitle>When works for you?</DialogTitle>
                    <DialogContent className='poll-form'>
                        <Field
                            label='Channel'
                            validationMessage={errors.channel}
                        >
                            <Select
                                value={form.channel}
                                onChange={(event, data) => change({channel: data.value})}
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
                        <Field
                            label='Title'
                            validationMessage={errors.title}
                        >
                            <Input
                                value={form.title}
                                placeholder='Sunday dinner'
                                onChange={(event, data) => change({title: data.value})}
                            />
                        </Field>
                        <Field
                            label='Details (optional)'
                            validationMessage={errors.description}
                        >
                            <Textarea
                                value={form.description}
                                onChange={(event, data) => change({description: data.value})}
                            />
                        </Field>
                        <Field
                            label='Dates, one per line'
                            hint='A date alone means all day.'
                            validationMessage={errors.options}
                        >
                            <Textarea
                                value={form.options}
                                rows={4}
                                placeholder={'Sat Jan 9\nJan 10 5pm-8pm'}
                                onChange={(event, data) => change({options: data.value})}
                            />
                        </Field>
                        <Field
                            label='Vote by (optional)'
                            validationMessage={errors.deadline}
                        >
                            <Input
                                type='datetime-local'
                                value={form.deadline}
                                onChange={(event, data) => change({deadline: data.value})}
                            />
                        </Field>
                        <Field
                            label='Must attend (optional)'
                            validationMessage={errors.must_attend}
                        >
                            <div className='poll-members'>
                                {members.map((u) => (
                                    <Checkbox
                                        key={u.id}
                                        label={u.first_name || u.username}
                                        checked={form.mustAttend.includes(u.id)}
                                        onChange={(event, data) => change({
                                            mustAttend: data.checked ?
                                                [...form.mustAttend, u.id] :
                                                form.mustAttend.filter((id) => id !== u.id),
                                        })}
                                    />
                                ))}
                            </div>
                        </Field>
                    </DialogContent>
                    <DialogActions>
                        <Button
                            appearance='secondary'
                            onClick={close}
                        >Close</Button>
                        <Button
                            appearance='primary'
                            disabled={isSaving}
                            onClick={save}
                        >Post poll</Button>
                    </DialogActions>
                </DialogBody>
            </DialogSurface>
        </Dialog>
    );
};

export default PollModal;

<script lang="ts">
	// App-wide click-to-call layer (#130): the one open CallConfirm (any Call
	// button asks through requestCall), the call tray, and the "My Tailgate
	// phone" editor from the user menu. Operator and Admin only.
	import { canOperate } from '#lib/stores/session.js';
	import { callRequest, closeCallRequest, myPhoneEditor } from '#lib/stores/tailgate.js';
	import CallConfirm from './CallConfirm.svelte';
	import CallTray from './CallTray.svelte';
	import MyPhoneEditor from './MyPhoneEditor.svelte';
</script>

{#if $canOperate}
	{#if $callRequest}
		{#key $callRequest}
			<CallConfirm request={$callRequest} onClose={closeCallRequest} />
		{/key}
	{/if}
	{#if $myPhoneEditor}
		<MyPhoneEditor onClose={() => myPhoneEditor.set(false)} />
	{/if}
	<CallTray />
{/if}

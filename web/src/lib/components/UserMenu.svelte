<script lang="ts">
	import { currentUser, logout, canOperate } from '#lib/stores/session.js';
	import { myPhone, myPhoneEditor, tailgateLink, loadMyPhone } from '#lib/stores/tailgate.js';

	let {
		position = 'toolbar'
	}: {
		position?: 'toolbar' | 'rail';
	} = $props();

	let open = $state(false);

	// "My Tailgate phone: 2101" for operators while a Tailgate is linked.
	let showPhone = $derived($canOperate && $tailgateLink.linked);
	$effect(() => {
		if (open && showPhone) void loadMyPhone();
	});

	function openPhone() {
		open = false;
		myPhoneEditor.set(true);
	}

	function handleLogout() {
		open = false;
		logout();
	}

	const roleLabels: Record<string, string> = {
		observer: 'Observer',
		plotter: 'Plotter',
		operator: 'Operator',
		admin: 'Admin'
	};
</script>

{#if $currentUser}
	<div
		class="user-menu"
		class:rail-position={position === 'rail'}
		onfocusout={(e) => {
			// Close when focus leaves the menu; tabbing into it keeps it open.
			const to = e.relatedTarget as Node | null;
			if (to && e.currentTarget.contains(to)) return;
			setTimeout(() => (open = false), 200);
		}}
	>
		<button
			class="user-btn"
			onclick={() => (open = !open)}
			title={$currentUser.name}
		>
			<span class="user-initial">{$currentUser.name[0].toUpperCase()}</span>
		</button>

		{#if open}
			<div class="dropdown" class:dropdown-rail={position === 'rail'}>
				<div class="user-info">
					<span class="user-name">{$currentUser.name}</span>
					<span class="user-role">{roleLabels[$currentUser.role] ?? $currentUser.role}</span>
				</div>
				{#if showPhone}
					<button class="dropdown-btn" onmousedown={openPhone} onclick={openPhone}>
						My Tailgate phone: {$myPhone.extension ?? 'not set'}
					</button>
				{/if}
				<button class="dropdown-btn" onmousedown={handleLogout}>
					Disconnect
				</button>
			</div>
		{/if}
	</div>
{/if}

<style>
	.user-menu {
		position: relative;
	}

	.user-btn {
		display: flex;
		align-items: center;
		justify-content: center;
		width: 30px;
		height: 30px;
		border-radius: 50%;
		background: var(--color-accent);
		border: none;
		color: white;
		font-size: 0.75rem;
		font-weight: 700;
		cursor: pointer;
		transition: opacity var(--duration-fast);
	}

	.user-btn:hover {
		opacity: 0.85;
	}

	.dropdown {
		position: absolute;
		top: calc(100% + 6px);
		right: 0;
		min-width: 160px;
		background: var(--color-surface);
		border: 1px solid var(--color-primary);
		border-radius: var(--radius-md);
		box-shadow: var(--shadow-md);
		overflow: hidden;
		z-index: 10;
	}

	.dropdown-rail {
		top: auto;
		bottom: 0;
		right: calc(100% + 8px);
	}

	.user-info {
		padding: 10px 12px;
		border-bottom: 1px solid var(--color-primary);
	}

	.user-name {
		display: block;
		font-size: 0.85rem;
		font-weight: 600;
	}

	.user-role {
		font-size: 0.7rem;
		color: var(--color-text-muted);
		text-transform: uppercase;
		letter-spacing: 0.05em;
	}

	.dropdown-btn {
		display: block;
		width: 100%;
		padding: 8px 12px;
		background: none;
		border: none;
		color: var(--color-text-muted);
		font-size: 0.8rem;
		text-align: left;
		cursor: pointer;
		transition: background var(--duration-fast), color var(--duration-fast);
	}

	.dropdown-btn:hover {
		background: var(--color-primary);
		color: var(--color-text);
	}
</style>

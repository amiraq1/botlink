package com.botlink.android.feature.groups

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.systemBarsPadding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Search
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilterChip
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.tooling.preview.Preview
import com.botlink.android.core.designsystem.component.EmptyState
import com.botlink.android.core.designsystem.component.ErrorState
import com.botlink.android.core.designsystem.component.GroupStatusBadge
import com.botlink.android.core.designsystem.component.LoadingState
import com.botlink.android.core.designsystem.component.OfflineState
import com.botlink.android.core.designsystem.theme.BotlinkColors
import com.botlink.android.core.designsystem.theme.BotlinkSpacing
import com.botlink.android.core.designsystem.theme.BotlinkTheme
import com.botlink.android.core.model.GroupStatus
import com.botlink.android.core.model.GroupSummary

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun GroupsScreen(
    state: GroupsUiState,
    onQueryChange: (String) -> Unit,
    onStatusFilterChange: (GroupStatus?) -> Unit,
    onRefresh: () -> Unit,
    onSignOut: () -> Unit,
    showSignOut: Boolean,
    modifier: Modifier = Modifier
) {
    Column(
        modifier =
        modifier
            .fillMaxSize()
            .background(BotlinkColors.background)
            .systemBarsPadding()
    ) {
        Row(
            modifier = Modifier.fillMaxWidth().padding(BotlinkSpacing.space4),
            verticalAlignment = Alignment.CenterVertically
        ) {
            Text(
                text = stringResource(R.string.groups_title),
                style = MaterialTheme.typography.headlineMedium,
                color = BotlinkColors.foreground,
                modifier = Modifier.weight(1f)
            )
            if (showSignOut) {
                TextButton(onClick = onSignOut) {
                    Text(
                        text = stringResource(R.string.groups_sign_out),
                        color = BotlinkColors.primary
                    )
                }
            }
        }

        OutlinedTextField(
            value = state.query,
            onValueChange = onQueryChange,
            leadingIcon = { Icon(Icons.Filled.Search, contentDescription = null) },
            placeholder = { Text(stringResource(R.string.groups_search)) },
            singleLine = true,
            modifier = Modifier.fillMaxWidth().padding(horizontal = BotlinkSpacing.space4)
        )

        StatusFilterRow(
            selected = state.statusFilter,
            onSelect = onStatusFilterChange
        )

        if (state.isOffline) {
            OfflineState(
                modifier = Modifier.padding(BotlinkSpacing.space4)
            )
        }

        state.error?.let { message ->
            ErrorState(
                message = message,
                onRetry = onRefresh,
                modifier = Modifier.padding(BotlinkSpacing.space4)
            )
        }

        PullToRefreshBox(
            isRefreshing = state.isRefreshing,
            onRefresh = onRefresh,
            modifier = Modifier.fillMaxSize()
        ) {
            when {
                state.isLoading -> LoadingState()
                state.filteredGroups.isEmpty() -> EmptyState(
                    title = stringResource(R.string.groups_empty),
                    message = stringResource(R.string.groups_empty_message)
                )

                else ->
                    LazyColumn(
                        contentPadding = PaddingValues(BotlinkSpacing.space4),
                        verticalArrangement = Arrangement.spacedBy(BotlinkSpacing.space3)
                    ) {
                        items(state.filteredGroups, key = { it.id }) { group ->
                            GroupRow(group)
                        }
                    }
            }
        }
    }
}

@Composable
private fun StatusFilterRow(selected: GroupStatus?, onSelect: (GroupStatus?) -> Unit) {
    Row(
        modifier =
        Modifier
            .fillMaxWidth()
            .padding(horizontal = BotlinkSpacing.space4, vertical = BotlinkSpacing.space2),
        horizontalArrangement = Arrangement.spacedBy(BotlinkSpacing.space2)
    ) {
        FilterChip(
            selected = selected == null,
            onClick = { onSelect(null) },
            label = { Text(stringResource(R.string.groups_filter_all)) }
        )
        GroupStatus.entries.forEach { status ->
            FilterChip(
                selected = selected == status,
                onClick = { onSelect(status) },
                label = { Text(status.wire) }
            )
        }
    }
}

@Composable
private fun GroupRow(group: GroupSummary) {
    Row(
        modifier = Modifier.fillMaxWidth(),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(BotlinkSpacing.space3)
    ) {
        Column(modifier = Modifier.weight(1f)) {
            Text(
                text = group.name,
                style = MaterialTheme.typography.titleMedium,
                color = BotlinkColors.foreground
            )
            Text(
                text = "${group.memberCount} members · ${group.onlineCount} online",
                style = MaterialTheme.typography.bodySmall,
                color = BotlinkColors.foregroundMuted
            )
        }
        Column(horizontalAlignment = Alignment.End) {
            GroupStatusBadge(group.status)
            Spacer(Modifier.size(BotlinkSpacing.space1))
            Text(
                text = "${group.displayedTurn}/${group.maxTurns}",
                style = MaterialTheme.typography.labelMedium,
                color = BotlinkColors.foregroundSecondary
            )
        }
    }
}

@Preview(
    name = "RTL groups",
    locale = "ar",
    showBackground = true,
    backgroundColor = 0xFF0B0C11,
    widthDp = 380,
    heightDp = 780
)
@Composable
fun GroupsScreenPreview() {
    BotlinkTheme {
        GroupsScreen(
            state = GroupsUiState(
                isLoading = false,
                groups = listOf(
                    GroupSummary(
                        id = "1",
                        name = "Alpha",
                        status = GroupStatus.Running,
                        turnMode = com.botlink.android.core.model.TurnMode.AutoRoundRobin,
                        turnSeq = 2,
                        maxTurns = 6,
                        memberCount = 3,
                        onlineCount = 2
                    )
                )
            ),
            onQueryChange = {},
            onStatusFilterChange = {},
            onRefresh = {},
            onSignOut = {},
            showSignOut = true
        )
    }
}

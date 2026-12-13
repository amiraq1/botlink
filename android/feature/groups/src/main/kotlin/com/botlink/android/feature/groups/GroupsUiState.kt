package com.botlink.android.feature.groups

import com.botlink.android.core.model.GroupStatus
import com.botlink.android.core.model.GroupSummary

data class GroupsUiState(
    val groups: List<GroupSummary> = emptyList(),
    val query: String = "",
    val statusFilter: GroupStatus? = null,
    val isLoading: Boolean = true,
    val isRefreshing: Boolean = false,
    val error: String? = null,
    val isOffline: Boolean = false
) {
    val filteredGroups: List<GroupSummary>
        get() = groups.filter { group ->
            (statusFilter == null || group.status == statusFilter) &&
                (query.isBlank() || group.name.contains(query, ignoreCase = true))
        }
}

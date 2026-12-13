package com.botlink.android.feature.groups

import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import com.botlink.android.core.model.GroupStatus
import com.botlink.android.core.network.ApiError
import com.botlink.android.core.network.ApiResult
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

class GroupsViewModel(private val repository: GroupsRepository) : ViewModel() {
    private val _state = MutableStateFlow(GroupsUiState())
    val state: StateFlow<GroupsUiState> = _state.asStateFlow()

    private var refreshJob: Job? = null

    init {
        viewModelScope.launch {
            repository.observeGroups().collect { groups ->
                _state.update { it.copy(groups = groups, isLoading = false) }
            }
        }
    }

    fun onQueryChange(value: String) {
        _state.update { it.copy(query = value) }
    }

    fun onStatusFilterChange(value: GroupStatus?) {
        _state.update { it.copy(statusFilter = value) }
    }

    fun refresh() {
        if (refreshJob?.isActive == true) {
            return
        }
        refreshJob = viewModelScope.launch {
            _state.update { it.copy(isRefreshing = true, error = null, isOffline = false) }
            when (val result = repository.refresh()) {
                is ApiResult.Success ->
                    _state.update { it.copy(isRefreshing = false) }

                is ApiResult.Failure -> {
                    val offline = result.error is ApiError.Network
                    _state.update {
                        it.copy(
                            isRefreshing = false,
                            isOffline = offline,
                            error = errorMessage(result.error)
                        )
                    }
                }
            }
        }
    }

    private fun errorMessage(error: ApiError): String? = when (error) {
        ApiError.Unauthorized, ApiError.BadCredentials -> null
        is ApiError.Redirected -> error.status.toString()
        is ApiError.RateLimited -> null
        is ApiError.Http -> error.serverMessage
        is ApiError.Network -> null
        is ApiError.Malformed -> error.detail
    }
}

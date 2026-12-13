package com.botlink.android.core.model

/** Who speaks next, as configured on the server. */
enum class TurnMode(val wire: String) {
    AutoRoundRobin("auto_round_robin"),
    LeaderRound("leader_round"),
    Review("review"),
    Parallel("parallel")
    ;

    companion object {
        fun fromWire(value: String): TurnMode? = entries.firstOrNull { it.wire == value }
    }
}

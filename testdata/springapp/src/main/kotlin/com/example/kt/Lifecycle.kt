package com.example.kt

import org.springframework.context.annotation.Bean
import org.springframework.context.annotation.Configuration

@Configuration
class LifecycleConfig {
    @Bean(initMethod = "start", destroyMethod = "shutdown")
    fun engine() = Engine()
}

class Engine {
    fun start() = Unit

    fun shutdown() = Unit

    fun restart() = Unit // dead
}

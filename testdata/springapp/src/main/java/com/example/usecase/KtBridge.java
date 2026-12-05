package com.example.usecase;

import com.example.kt.Config;
import jakarta.annotation.PostConstruct;
import org.springframework.stereotype.Component;

@Component
public class KtBridge {
    @PostConstruct
    void init() {
        new Config().getTimeout();
    }
}

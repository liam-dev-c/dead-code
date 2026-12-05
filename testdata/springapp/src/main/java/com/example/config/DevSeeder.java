package com.example.config;

import org.springframework.context.annotation.Bean;
import org.springframework.context.annotation.Profile;
import org.springframework.stereotype.Component;

// Profile names must not be mistaken for references to members named like them.
@Component
@Profile({"dev", "local"})
public class DevSeeder {
    @Bean
    @Profile("!prod")
    Object seeder() {
        return null;
    }

    public void local() {} // dead
}

class Profiles { // dead
    static void dev() {}

    static void prod() {}
}

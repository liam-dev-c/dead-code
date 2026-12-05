package com.example.config;

import jakarta.validation.constraints.Size;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.context.annotation.Bean;
import org.springframework.security.access.prepost.PreAuthorize;
import org.springframework.stereotype.Component;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.RestController;
import com.acme.hooks.AcmeHook;

// Strings that are paths, placeholders, bean names or messages must not keep
// members named like their words alive; SpEL and method names must.
@RestController
public class AnnotationStrings {
    @Value("${orders.limit}")
    int limitValue;

    @Value("#{stringHelpers.size()}")
    int sizeValue;

    @GetMapping("/orders/{status}")
    @AcmeHook(callback = "onHook")
    @PreAuthorize("@stringHelpers.allowed(#status)")
    public String orders(@Size(message = "count too large") String status) {
        return "" + limitValue + sizeValue;
    }

    @Bean(initMethod = "warmUp")
    StringHelpers stringHelpers() {
        return new StringHelpers();
    }
}

class StringHelpers {
    int size() { return 0; }

    boolean allowed(String s) { return true; }

    void warmUp() {}

    void orders() {} // dead

    void status() {} // dead

    void limit() {} // dead

    void count() {} // dead

    // Named in a string of an annotation the rules do not know: it might be a
    // callback, so it is reported with medium confidence.
    void onHook() {} // dead:medium
}

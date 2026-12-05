package com.example.web;

import jakarta.servlet.FilterChain;
import jakarta.servlet.http.HttpServletRequest;
import jakarta.servlet.http.HttpServletResponse;
import org.springframework.stereotype.Component;
import org.springframework.web.filter.OncePerRequestFilter;

@Component
public class TraceFilter extends OncePerRequestFilter {
    @Override
    protected void doFilterInternal(HttpServletRequest req, HttpServletResponse res, FilterChain chain) {
        chain.doFilter(req, res);
    }

    protected void notAnOverride() {} // dead:medium

    public void legacyHook() { // dead:medium
        assist();
    }

    private void assist() {} // dead:medium

    @SuppressWarnings("unused")
    private void keptOnPurpose() { // dead:medium
    }
}

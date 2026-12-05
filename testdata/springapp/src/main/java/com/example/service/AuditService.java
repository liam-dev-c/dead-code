package com.example.service;

import org.springframework.stereotype.Service;
import com.acme.hooks.SomeFrameworkHook;

@Service
public class AuditService {
    public void audit() {} // dead !test

    @SomeFrameworkHook
    public void hook() {} // dead:medium
}
